package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ListMatches exposes the Match aggregate to the capability gateway. Keeping
// this read on the same repository gives authorization a transactionally
// consistent view of the current blue binding and its environments.
func (r *AssignmentRepository) ListMatches(ctx context.Context, campaignID string) ([]matches.Match, error) {
	return listMatches(ctx, r.pool, campaignID)
}

// Both the campaign API and observation gateway need the same membership
// history, including retirement status for exact-revision re-imports.
func listMatches(ctx context.Context, pool *pgxpool.Pool, campaignID string) ([]matches.Match, error) {
	rows, err := pool.Query(ctx, `
		SELECT g.id,g.campaign_id,g.red_team_id,COALESCE(o.team_id,g.blue_team_id,''),g.max_active_environments,
		       e.assignment_id,e.scenario_revision_id,e.ordinal,COALESCE(a.retired_at IS NOT NULL,false)
		FROM matches g
		LEFT JOIN match_observers o ON o.match_id=g.id
		LEFT JOIN match_environments e ON e.match_id=g.id
		LEFT JOIN assignments a ON a.id=e.assignment_id
		WHERE g.campaign_id=$1
		ORDER BY g.id,e.ordinal,e.assignment_id
	`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]matches.Match, 0)
	for rows.Next() {
		var g matches.Match
		var assignmentID, revisionID *string
		var ordinal *int
		var retired bool
		if err := rows.Scan(&g.ID, &g.CampaignID, &g.RedTeamID, &g.BlueTeamID, &g.MaxActiveEnvironments, &assignmentID, &revisionID, &ordinal, &retired); err != nil {
			return nil, err
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != g.ID {
			groups = append(groups, g)
		}
		if assignmentID != nil {
			groups[len(groups)-1].Environments = append(groups[len(groups)-1].Environments, matches.Environment{AssignmentID: *assignmentID, ScenarioRevisionID: *revisionID, Ordinal: *ordinal, Retired: retired})
		}
	}
	return groups, rows.Err()
}

// readAssignmentColumns is the column list both assignment read queries
// select. It omits topology_name and inputs_digest because neither feeds the
// HTTP API; topology_name in particular is
// a trap — reading it back and projecting phase from it would diverge from
// the name the loop derives.
const readAssignmentColumns = `
		id, campaign_id, team_id, revision_id, canary_variable,
		ready_deadline_at, outcome, failure_class, failure_message, generation, version, active, intent_revision, suspend_revision, runtime_identity, retired_at IS NOT NULL, history_visible, admin_paused, admin_archived_at IS NOT NULL, suspend_pending, COALESCE((SELECT state FROM assignment_cleanup WHERE assignment_id=assignments.id),''),
 ARRAY(SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id WHERE m.assignment_id=assignments.id ORDER BY s.team_id),
 COALESCE((SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id WHERE m.assignment_id=assignments.id AND s.role='red'),''),
COALESCE((SELECT COALESCE(o.team_id,g.blue_team_id) FROM match_environments e JOIN matches g ON g.id=e.match_id LEFT JOIN match_observers o ON o.match_id=g.id WHERE e.assignment_id=assignments.id),'')
`

// ListAssignments returns every assignment of one campaign, ordered by id.
// It does not filter by campaign state: the overview is a projection over
// whatever was committed, and hiding a draft campaign's rows would be a policy
// decision the store has no business making.
func (r *AssignmentRepository) ListAssignments(ctx context.Context, campaignID string) ([]assignmentquery.Assignment, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE campaign_id = $1
		ORDER BY id
	`, campaignID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list assignments for campaign %s: %w", campaignID, err)
	}
	defer rows.Close()

	var out []assignmentquery.Assignment
	for rows.Next() {
		row, err := scanAssignmentRow(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan assignment: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate assignments: %w", err)
	}
	ids := make([]string, 0, len(out))
	for _, row := range out {
		ids = append(ids, row.Assignment.ID)
	}
	decisions, err := readReleases(ctx, r.pool, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Release = decisions[out[i].Assignment.ID]
	}
	return out, nil
}

// GetAssignment returns one assignment by id, or query.ErrNotFound when no such row
// exists.
func (r *AssignmentRepository) GetAssignment(ctx context.Context, assignmentID string) (assignmentquery.Assignment, error) {
	row, err := scanAssignmentRow(r.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE id = $1
	`, assignmentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assignmentquery.Assignment{}, query.ErrNotFound
	}
	if err != nil {
		return assignmentquery.Assignment{}, fmt.Errorf("postgres: get assignment %s: %w", assignmentID, err)
	}
	decisions, err := readReleases(ctx, r.pool, []string{row.Assignment.ID})
	if err != nil {
		return assignmentquery.Assignment{}, err
	}
	row.Release = decisions[row.Assignment.ID]
	return row, nil
}

// ListAssignmentsForTeam returns every assignment of one team within one
// campaign, ordered by the scenario's ordinal (the order the campaign presents
// them in), with the scenario display name and ordinal attached so a contestant
// can tell which problem each assignment is. It backs the "one team's
// environments" overview a scoring/access layer needs when it only knows the
// team, not the assignment ids.
func (r *AssignmentRepository) ListAssignmentsForTeam(ctx context.Context, campaignID, teamID string) ([]assignmentquery.Assignment, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT a.id, a.campaign_id, a.team_id, a.revision_id, a.canary_variable,
			a.ready_deadline_at, a.outcome, a.failure_class, a.failure_message, a.generation, a.version, a.active, a.intent_revision, a.suspend_revision, a.runtime_identity, a.retired_at IS NOT NULL, a.history_visible, a.admin_paused, a.admin_archived_at IS NOT NULL, a.suspend_pending, COALESCE((SELECT state FROM assignment_cleanup WHERE assignment_id=a.id),''),
			cs.display_name, cs.ordinal,
 ARRAY(SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id WHERE m.assignment_id=a.id ORDER BY s.team_id),
 COALESCE((SELECT s.team_id FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id WHERE m.assignment_id=a.id AND s.role='red'),''),
COALESCE((SELECT COALESCE(o.team_id,g.blue_team_id) FROM match_environments e JOIN matches g ON g.id=e.match_id LEFT JOIN match_observers o ON o.match_id=g.id WHERE e.assignment_id=a.id),''),
 COALESCE((SELECT m.id FROM assignment_match_scope m WHERE m.assignment_id=a.id),''),
 COALESCE((SELECT t.name FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' JOIN campaign_teams t ON t.campaign_id=a.campaign_id AND t.team_id=s.team_id WHERE m.assignment_id=a.id),'')
		FROM assignments a
		JOIN campaign_scenarios cs ON cs.campaign_id = a.campaign_id AND cs.revision_id = a.revision_id
		WHERE a.campaign_id = $1 AND a.retired_at IS NULL AND cs.retired_at IS NULL AND (
			EXISTS (SELECT 1 FROM assignment_match_scope m JOIN match_seats ms ON ms.match_id=m.id AND ms.role='red' AND ms.team_id=$2 WHERE m.assignment_id=a.id)
			OR EXISTS (SELECT 1 FROM match_environments e JOIN matches g ON g.id=e.match_id LEFT JOIN match_observers o ON o.match_id=g.id WHERE e.assignment_id=a.id AND COALESCE(o.team_id,g.blue_team_id)=$2)
		)
		ORDER BY cs.ordinal
	`, campaignID, teamID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list assignments for team %s in campaign %s: %w", teamID, campaignID, err)
	}
	defer rows.Close()

	var out []assignmentquery.Assignment
	for rows.Next() {
		row, err := scanAssignmentRowWithScenario(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan assignment: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate assignments: %w", err)
	}
	ids := make([]string, 0, len(out))
	for _, row := range out {
		ids = append(ids, row.Assignment.ID)
	}
	decisions, err := readReleases(ctx, r.pool, ids)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Release = decisions[out[i].Assignment.ID]
	}
	return out, nil
}

// GetAssignmentByTriple returns the single assignment a team owns for one
// scenario revision within a campaign, or query.ErrNotFound. The triple is unique:
// DeriveAssignmentID derives the primary key from exactly these three inputs,
// so a duplicate can never exist.
func (r *AssignmentRepository) GetAssignmentByTriple(ctx context.Context, campaignID, teamID, revisionID string) (assignmentquery.Assignment, error) {
	row, err := scanAssignmentRow(r.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE campaign_id = $1 AND team_id = $2 AND revision_id = $3 AND retired_at IS NULL
	`, campaignID, teamID, revisionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return assignmentquery.Assignment{}, query.ErrNotFound
	}
	if err != nil {
		return assignmentquery.Assignment{}, fmt.Errorf("postgres: get assignment for team %s scenario %s: %w", teamID, revisionID, err)
	}
	decisions, err := readReleases(ctx, r.pool, []string{row.Assignment.ID})
	if err != nil {
		return assignmentquery.Assignment{}, err
	}
	row.Release = decisions[row.Assignment.ID]
	return row, nil
}

func scanAssignmentRow(row rowScanner) (assignmentquery.Assignment, error) {
	var (
		a                     campaign.Assignment
		version               int64
		outcome, failureClass *string
		failureMessage        *string
		canaryRaw             string
		participants          []string
	)
	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID, &canaryRaw,
		&a.ReadyDeadlineAt, &outcome, &failureClass, &failureMessage, &a.Generation, &version, &a.Active, &a.IntentRevision, &a.SuspendRevision, &a.RuntimeIdentity, &a.Retired, &a.HistoryVisible, &a.AdminPaused, &a.AdminArchived, &a.SuspendPending, &a.CleanupState, &participants, &a.RedTeamID, &a.BlueTeamID,
	); err != nil {
		return assignmentquery.Assignment{}, err
	}
	copy(a.ParticipantTeams[:], participants)
	return finishAssignmentRow(a, version, canaryRaw, outcome, failureClass, failureMessage), nil
}

// scanAssignmentRowWithScenario scans the same columns as scanAssignmentRow plus
// the campaign scenario's display name and ordinal, which ListAssignmentsForTeam
// joins in for the contestant overview.
func scanAssignmentRowWithScenario(row rowScanner) (assignmentquery.Assignment, error) {
	var (
		a                     campaign.Assignment
		version               int64
		outcome, failureClass *string
		failureMessage        *string
		canaryRaw             string
		participants          []string
		displayName           string
		matchID, redTeamName  string
		ordinal               int
	)
	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID, &canaryRaw,
		&a.ReadyDeadlineAt, &outcome, &failureClass, &failureMessage, &a.Generation, &version, &a.Active, &a.IntentRevision, &a.SuspendRevision, &a.RuntimeIdentity, &a.Retired, &a.HistoryVisible, &a.AdminPaused, &a.AdminArchived, &a.SuspendPending, &a.CleanupState,
		&displayName, &ordinal, &participants, &a.RedTeamID, &a.BlueTeamID, &matchID, &redTeamName,
	); err != nil {
		return assignmentquery.Assignment{}, err
	}
	copy(a.ParticipantTeams[:], participants)
	out := finishAssignmentRow(a, version, canaryRaw, outcome, failureClass, failureMessage)
	out.MatchID = matchID
	out.RedTeamName = redTeamName
	out.DisplayName = displayName
	out.Ordinal = ordinal
	return out, nil
}

// finishAssignmentRow decodes the raw nullable columns shared by every
// assignment scan into a filled assignmentquery.Assignment.
func finishAssignmentRow(a campaign.Assignment, version int64, canaryRaw string, outcome, failureClass, failureMessage *string) assignmentquery.Assignment {
	a.ControlVersion = version
	a.CanaryFlags = decodeFlags(canaryRaw)
	if outcome != nil {
		o := campaign.Outcome(*outcome)
		a.Outcome = &o
	}
	if failureClass != nil {
		a.FailureClass = campaign.FailureClass(*failureClass)
	}
	if failureMessage != nil {
		a.FailureMessage = *failureMessage
	}
	return assignmentquery.Assignment{Assignment: a, Version: version}
}

// ListEvents returns one assignment's event timeline in ascending time order,
// with the serial id as a tiebreaker so two events sharing a timestamp keep
// their insertion order.
func (r *AssignmentRepository) ListEvents(ctx context.Context, assignmentID string) ([]assignmentquery.Event, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT occurred_at, actor, from_phase, to_phase, reason, message, observed, conditions
		FROM assignment_events
		WHERE assignment_id = $1
		ORDER BY occurred_at ASC, id ASC
	`, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list events for assignment %s: %w", assignmentID, err)
	}
	defer rows.Close()

	var out []assignmentquery.Event
	for rows.Next() {
		var (
			event      assignmentquery.Event
			conditions []byte
		)
		if err := rows.Scan(
			&event.OccurredAt, &event.Actor, &event.FromPhase, &event.ToPhase,
			&event.Reason, &event.Message, &event.Observed, &conditions,
		); err != nil {
			return nil, fmt.Errorf("postgres: scan event: %w", err)
		}
		event.Conditions = decodeConditions(conditions)
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate events: %w", err)
	}
	return out, nil
}

// decodeConditions turns a jsonb column's bytes back into a condition slice.
// SQL NULL becomes an empty (non-nil) slice because the API contract exposes
// conditions as an array, never null; the nil-vs-snapshot distinction the
// ledger keeps is carried by assignmentquery.Event.Observed, not by this slice.
func decodeConditions(raw []byte) []campaign.Condition {
	if raw == nil {
		return []campaign.Condition{}
	}
	var conditions []campaign.Condition
	if err := json.Unmarshal(raw, &conditions); err != nil {
		// A condition snapshot we wrote ourselves always unmarshals; this
		// branch only guards against a hand-edited row, in which case an
		// empty slice is more honest than crashing the whole timeline.
		return []campaign.Condition{}
	}
	if conditions == nil {
		return []campaign.Condition{}
	}
	return conditions
}

// ListObservations returns one assignment's observation references, ordered by
// occurrence. Each row is bounded metadata plus an external reference — raw
// sensor events stay in the external observability system, never here.
func (r *AssignmentRepository) ListObservations(ctx context.Context, assignmentID string) ([]assignmentquery.Observation, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT source, external_ref, occurred_at, metadata
		FROM observations
		WHERE assignment_id = $1
		ORDER BY occurred_at
	`, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list observations %s: %w", assignmentID, err)
	}
	defer rows.Close()

	var out []assignmentquery.Observation
	for rows.Next() {
		var (
			o        assignmentquery.Observation
			metadata []byte
		)
		if err := rows.Scan(&o.Source, &o.ExternalRef, &o.OccurredAt, &metadata); err != nil {
			return nil, fmt.Errorf("postgres: scan observation: %w", err)
		}
		if err := json.Unmarshal(metadata, &o.Metadata); err != nil {
			return nil, fmt.Errorf("postgres: unmarshal observation metadata: %w", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate observations: %w", err)
	}
	return out, nil
}

// ListCanaryCandidates returns every (assignment_id, key, digest) triple in
// current-generation flag instances across all assignments. verify-flag searches the
// whole table rather than filter by assignment because a scoring platform
// submits a value without naming an assignment — answering which assignment
// and flag owns it is exactly the point. The order is deterministic so
// canary.Identify's first-match behavior is stable.
func (r *AssignmentRepository) ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT f.assignment_id, f.objective_key, f.digest
 FROM flag_instances f JOIN assignments a ON a.id=f.assignment_id AND a.generation=f.generation AND a.retired_at IS NULL
 ORDER BY f.assignment_id, f.objective_key
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list canary candidates: %w", err)
	}
	defer rows.Close()

	var out []canary.Candidate
	for rows.Next() {
		var candidate canary.Candidate
		if err := rows.Scan(&candidate.AssignmentID, &candidate.FlagName, &candidate.Digest); err != nil {
			return nil, fmt.Errorf("postgres: scan canary candidate: %w", err)
		}
		out = append(out, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate canary candidates: %w", err)
	}
	return out, nil
}
