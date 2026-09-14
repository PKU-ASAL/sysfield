package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
)

// ErrNotFound reports that a read looked for a row that does not exist. The
// HTTP adapter maps it to 404; the reconcile store never needs it because
// LoadActive works over a set, not a keyed lookup.
var ErrNotFound = errors.New("postgres: not found")

// Reader is the HTTP read path's view of the database, kept deliberately
// separate from Store. Store implements the reconcile ports
// (AssignmentStore/EventAppender) and is shaped for the convergence loop:
// LoadActive hands back everything relevant and lets campaign.Decide sort out
// what to do. The HTTP API asks different questions — "list one campaign's
// assignments", "show one assignment's timeline", "which assignment owns this
// value" — and answering them over the same pool is a different concern, not
// a different database.
type Reader struct {
	pool *pgxpool.Pool
}

// NewReader builds a Reader over an already-connected pool.
func NewReader(pool *pgxpool.Pool) *Reader {
	return &Reader{pool: pool}
}

// AssignmentRow is one assignment as the read path sees it. TopologyName is
// deliberately not populated: the stored column is a reconciliation artifact
// the convergence loop itself ignores in favor of campaign.DeriveTopologyName,
// and the HTTP layer re-derives the name the same way so its phase projection
// matches the topology the loop actually created.
type AssignmentRow struct {
	Assignment campaign.Assignment
	Version    int64
}

// EventRow is one assignment_events row read back for the timeline. Conditions
// is never nil here: the ledger stores SQL NULL for "no snapshot was taken"
// (a ready event) and the API contract exposes an array, so the reader
// normalizes NULL to an empty slice. Observed already records the
// nil-vs-snapshot distinction the ledger cares about.
type EventRow struct {
	OccurredAt time.Time
	Actor      string
	FromPhase  string
	ToPhase    string
	Reason     string
	Message    string
	Observed   bool
	Conditions []campaign.Condition
}

// ObservationRow is one observations row read back for the observations
// endpoint. It carries only bounded metadata and an external reference — never
// the raw sensor events themselves, which live in the external observability
// system (see docs/design/observability-sensor.md).
type ObservationRow struct {
	Source      string
	ExternalRef string
	OccurredAt  time.Time
	Metadata    map[string]any
}

// readAssignmentColumns is the column list both assignment read queries
// select. It omits topology_name, inputs_digest and ready_deadline_at on
// purpose: none of them feed the HTTP API, and topology_name in particular is
// a trap — reading it back and projecting phase from it would diverge from
// the name the loop derives.
const readAssignmentColumns = `
		id, campaign_id, team_id, revision_id, canary_variable,
		outcome, failure_class, failure_message, generation, version, active
`

// ListAssignments returns every assignment of one campaign, ordered by id.
// It does not filter by campaign state: the overview is a projection over
// whatever was committed, and hiding a draft campaign's rows would be a policy
// decision the store has no business making.
func (r *Reader) ListAssignments(ctx context.Context, campaignID string) ([]AssignmentRow, error) {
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

	var out []AssignmentRow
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
	return out, nil
}

// GetAssignment returns one assignment by id, or ErrNotFound when no such row
// exists.
func (r *Reader) GetAssignment(ctx context.Context, assignmentID string) (AssignmentRow, error) {
	row, err := scanAssignmentRow(r.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE id = $1
	`, assignmentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssignmentRow{}, ErrNotFound
	}
	if err != nil {
		return AssignmentRow{}, fmt.Errorf("postgres: get assignment %s: %w", assignmentID, err)
	}
	return row, nil
}

// ListAssignmentsForTeam returns every assignment of one team within one
// campaign, ordered by id. It backs the "one team's environments" overview a
// scoring/access layer needs when it only knows the team, not the assignment ids.
func (r *Reader) ListAssignmentsForTeam(ctx context.Context, campaignID, teamID string) ([]AssignmentRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE campaign_id = $1 AND team_id = $2
		ORDER BY id
	`, campaignID, teamID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list assignments for team %s in campaign %s: %w", teamID, campaignID, err)
	}
	defer rows.Close()

	var out []AssignmentRow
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
	return out, nil
}

// GetAssignmentByTriple returns the single assignment a team owns for one
// scenario revision within a campaign, or ErrNotFound. The triple is unique:
// DeriveAssignmentID derives the primary key from exactly these three inputs,
// so a duplicate can never exist.
func (r *Reader) GetAssignmentByTriple(ctx context.Context, campaignID, teamID, revisionID string) (AssignmentRow, error) {
	row, err := scanAssignmentRow(r.pool.QueryRow(ctx, `
		SELECT `+readAssignmentColumns+`
		FROM assignments
		WHERE campaign_id = $1 AND team_id = $2 AND revision_id = $3
	`, campaignID, teamID, revisionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return AssignmentRow{}, ErrNotFound
	}
	if err != nil {
		return AssignmentRow{}, fmt.Errorf("postgres: get assignment for team %s scenario %s: %w", teamID, revisionID, err)
	}
	return row, nil
}

func scanAssignmentRow(row rowScanner) (AssignmentRow, error) {
	var (
		a                     campaign.Assignment
		version               int64
		outcome, failureClass *string
		failureMessage        *string
		canaryRaw             string
	)
	if err := row.Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID, &canaryRaw,
		&outcome, &failureClass, &failureMessage, &a.Generation, &version, &a.Active,
	); err != nil {
		return AssignmentRow{}, err
	}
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

	return AssignmentRow{Assignment: a, Version: version}, nil
}

// ListEvents returns one assignment's event timeline in ascending time order,
// with the serial id as a tiebreaker so two events sharing a timestamp keep
// their insertion order.
func (r *Reader) ListEvents(ctx context.Context, assignmentID string) ([]EventRow, error) {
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

	var out []EventRow
	for rows.Next() {
		var (
			event      EventRow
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
// ledger keeps is carried by EventRow.Observed, not by this slice.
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
func (r *Reader) ListObservations(ctx context.Context, assignmentID string) ([]ObservationRow, error) {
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

	var out []ObservationRow
	for rows.Next() {
		var (
			o        ObservationRow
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
// the canaries table, across all assignments. verify-flag must search the
// whole table rather than filter by assignment because a scoring platform
// submits a value without naming an assignment — answering which assignment
// and flag owns it is exactly the point. The order is deterministic so
// canary.Identify's first-match behavior is stable.
func (r *Reader) ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT assignment_id, key, digest
		FROM canaries
		ORDER BY assignment_id, key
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

// CampaignTeamRow is one campaign_teams row read back for the campaign detail.
type CampaignTeamRow struct {
	ID   string
	Name string
}

// CampaignScenarioRow is one campaign_scenarios row read back for the campaign
// detail. Ordinal is the presentation order committed at build time.
type CampaignScenarioRow struct {
	RevisionID  string
	DisplayName string
	Ordinal     int
}

// CampaignRow is one campaigns row read back for the campaign list. It omits
// the team/scenario rosters — those are only needed on the detail view.
type CampaignRow struct {
	ID            string
	Name          string
	State         campaign.State
	Disclosure    string
	WindowOpenAt  time.Time
	WindowCloseAt time.Time
}

// ListCampaigns returns every campaign, ordered by id, without their team or
// scenario rosters. It backs GET /v1/campaigns — the admin overview that lists
// campaigns before drilling into one.
func (r *Reader) ListCampaigns(ctx context.Context) ([]CampaignRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, state, disclosure, window_open_at, window_close_at
		FROM campaigns
		ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list campaigns: %w", err)
	}
	defer rows.Close()

	var out []CampaignRow
	for rows.Next() {
		var (
			c     CampaignRow
			state string
		)
		if err := rows.Scan(&c.ID, &c.Name, &state, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt); err != nil {
			return nil, fmt.Errorf("postgres: scan campaign: %w", err)
		}
		c.State = campaign.State(state)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate campaigns: %w", err)
	}
	return out, nil
}

// TeamName returns one team's name within a campaign, or "" when the team does
// not exist. It backs the contestant self view, which knows only (campaign,
// team) from its token and wants a human label.
func (r *Reader) TeamName(ctx context.Context, campaignID, teamID string) (string, error) {
	var name string
	err := r.pool.QueryRow(ctx, `
		SELECT name FROM campaign_teams WHERE campaign_id = $1 AND team_id = $2
	`, campaignID, teamID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("postgres: team name: %w", err)
	}
	return name, nil
}

// CampaignDetailRow is a campaign's full read-back: the campaign row plus its
// frozen team and scenario rosters. It backs GET /v1/campaigns/{id}.
type CampaignDetailRow struct {
	Campaign  campaign.Campaign
	Teams     []CampaignTeamRow
	Scenarios []CampaignScenarioRow
}

// GetCampaignDetail reads one campaign together with its committed team and
// scenario rosters, or ErrNotFound when no such campaign exists. The rosters
// are frozen snapshots (campaign_teams / campaign_scenarios), so this is a
// stable view of what the campaign committed, independent of later builds.
func (r *Reader) GetCampaignDetail(ctx context.Context, campaignID string) (CampaignDetailRow, error) {
	var (
		c       campaign.Campaign
		state   string
		version int64
	)
	err := r.pool.QueryRow(ctx, `
		SELECT id, name, state, disclosure, window_open_at, window_close_at, max_teams, version
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&c.ID, &c.Name, &state, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt, &c.MaxTeams, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return CampaignDetailRow{}, ErrNotFound
	}
	if err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: get campaign %s: %w", campaignID, err)
	}
	c.State = campaign.State(state)
	c.Version = version

	detail := CampaignDetailRow{Campaign: c}

	teamRows, err := r.pool.Query(ctx, `
		SELECT team_id, name
		FROM campaign_teams
		WHERE campaign_id = $1
		ORDER BY team_id
	`, campaignID)
	if err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: list teams for campaign %s: %w", campaignID, err)
	}
	defer teamRows.Close()
	for teamRows.Next() {
		var t CampaignTeamRow
		if err := teamRows.Scan(&t.ID, &t.Name); err != nil {
			return CampaignDetailRow{}, fmt.Errorf("postgres: scan campaign team: %w", err)
		}
		detail.Teams = append(detail.Teams, t)
	}
	if err := teamRows.Err(); err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: iterate campaign teams: %w", err)
	}

	scenarioRows, err := r.pool.Query(ctx, `
		SELECT revision_id, display_name, ordinal
		FROM campaign_scenarios
		WHERE campaign_id = $1
		ORDER BY ordinal
	`, campaignID)
	if err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: list scenarios for campaign %s: %w", campaignID, err)
	}
	defer scenarioRows.Close()
	for scenarioRows.Next() {
		var sc CampaignScenarioRow
		if err := scenarioRows.Scan(&sc.RevisionID, &sc.DisplayName, &sc.Ordinal); err != nil {
			return CampaignDetailRow{}, fmt.Errorf("postgres: scan campaign scenario: %w", err)
		}
		detail.Scenarios = append(detail.Scenarios, sc)
	}
	if err := scenarioRows.Err(); err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: iterate campaign scenarios: %w", err)
	}

	return detail, nil
}

// ActivateAssignment switches a team's active problem: the target assignment is
// marked active and every other assignment of the same team is suspended. It
// returns the ids of the assignments that were suspended, which the caller must
// revoke access for. This is the max_active_per_team=1 special case; a larger
// cap needs a ranking policy here instead of "all others".
func (r *Reader) ActivateAssignment(ctx context.Context, campaignID, teamID, assignmentID string) ([]string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("postgres: begin activate assignment: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	var belongs bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM assignments WHERE id = $1 AND campaign_id = $2 AND team_id = $3)
	`, assignmentID, campaignID, teamID).Scan(&belongs); err != nil {
		return nil, fmt.Errorf("postgres: check activate assignment: %w", err)
	}
	if !belongs {
		return nil, ErrNotFound
	}

	rows, err := tx.Query(ctx, `
		SELECT id FROM assignments
		WHERE campaign_id = $1 AND team_id = $2 AND active AND id <> $3
		ORDER BY id
	`, campaignID, teamID, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: list active assignments: %w", err)
	}
	defer rows.Close()
	var suspended []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("postgres: scan active assignment: %w", err)
		}
		suspended = append(suspended, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate active assignments: %w", err)
	}

	if _, err := tx.Exec(ctx, `UPDATE assignments SET active = TRUE WHERE id = $1`, assignmentID); err != nil {
		return nil, fmt.Errorf("postgres: activate assignment: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE assignments SET active = FALSE WHERE campaign_id = $1 AND team_id = $2 AND id <> $3`, campaignID, teamID, assignmentID); err != nil {
		return nil, fmt.Errorf("postgres: suspend peers: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("postgres: commit activate assignment: %w", err)
	}
	return suspended, nil
}

// SetAccessCodeHash stores a campaign's access-code hash. The plaintext code is
// never persisted — only its sha256.
func (r *Reader) SetAccessCodeHash(ctx context.Context, campaignID, hash string) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE campaigns SET access_code_hash = $2 WHERE id = $1
	`, campaignID, hash)
	if err != nil {
		return fmt.Errorf("postgres: set access code hash %s: %w", campaignID, err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UserProfile is one imported participant: a student id plus an optional name.
type UserProfile struct {
	StudentID string
	Name      string
}

// UpsertUsers inserts or updates user rows by student id. A non-empty incoming
// name overwrites a blank existing one; a blank incoming name keeps the old one.
func (r *Reader) UpsertUsers(ctx context.Context, users []UserProfile) error {
	if len(users) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin upsert users: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	for _, u := range users {
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (student_id, name)
			VALUES ($1, $2)
			ON CONFLICT (student_id) DO UPDATE
				SET name = COALESCE(NULLIF(users.name, ''), EXCLUDED.name)
		`, u.StudentID, u.Name); err != nil {
			return fmt.Errorf("postgres: upsert user %s: %w", u.StudentID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit upsert users: %w", err)
	}
	return nil
}
