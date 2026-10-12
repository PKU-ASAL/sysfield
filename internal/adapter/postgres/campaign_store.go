package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/pku-asal/cyberfield/internal/app/query"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// CampaignRepository is the write half of the build use case: it commits a whole
// campaign — campaign, team and scenario snapshots, assignments, and flag instances —
// in one transaction. It is deliberately separate from Store (the reconcile
// assignment store) and Reader (the HTTP read path), the same way ScenarioStore
// is: committing a campaign is a different concern from converging assignments
// or projecting readiness.
type CampaignRepository struct {
	pool *pgxpool.Pool
}

// NewCampaignStore builds a CampaignRepository over an already-connected pool.
func NewCampaignRepository(pool *pgxpool.Pool) *CampaignRepository {
	return &CampaignRepository{pool: pool}
}

// Compile-time assertion that CampaignRepository satisfies the buildcampaign port.
var _ buildcampaign.CampaignStore = (*CampaignRepository)(nil)
var _ matchgroups.Reader = (*CampaignRepository)(nil)

func (s *CampaignRepository) ListGroups(ctx context.Context, campaignID string) ([]matchgroups.Group, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT g.id,g.campaign_id,g.red_team_id,COALESCE(g.blue_team_id,''),g.finalized,g.max_active_environments,
		       e.assignment_id,e.scenario_revision_id,e.ordinal
		FROM match_groups g
		LEFT JOIN match_group_environments e ON e.match_group_id=g.id
		WHERE g.campaign_id=$1
		ORDER BY g.id,e.ordinal,e.assignment_id
	`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]matchgroups.Group, 0)
	for rows.Next() {
		var g matchgroups.Group
		var assignmentID, revisionID *string
		var ordinal *int
		if err := rows.Scan(&g.ID, &g.CampaignID, &g.RedTeamID, &g.BlueTeamID, &g.Finalized, &g.MaxActiveEnvironments, &assignmentID, &revisionID, &ordinal); err != nil {
			return nil, err
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != g.ID {
			groups = append(groups, g)
		}
		if assignmentID != nil {
			groups[len(groups)-1].Environments = append(groups[len(groups)-1].Environments, matchgroups.Environment{AssignmentID: *assignmentID, ScenarioRevisionID: *revisionID, Ordinal: *ordinal})
		}
	}
	return groups, rows.Err()
}

// CommitCampaign inserts the whole roster in one transaction. Idempotency is
// ON CONFLICT DO NOTHING at every level: re-committing the same campaign id —
// with the same derived assignment ids and team/scenario pairs — is a no-op,
// never an error. Re-committing with an extended roster adds only the new rows,
// because every id in the commit is deterministic (the campaign id the caller
// supplied, and the assignment ids derived from campaign/team/revision).
//
// The five inserts run in foreign-key order: campaign, teams, scenarios,
// assignments, canaries. A scenario whose revision_id is not already in
// scenarios fails on the campaign_scenarios foreign key, which is correct —
// a campaign can only commit to a published revision.
func (s *CampaignRepository) CommitCampaign(ctx context.Context, commit buildcampaign.CampaignCommit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin campaign commit: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after a committed tx is a documented no-op

	c := commit.Campaign
	disclosure := c.Disclosure
	if disclosure == "" {
		disclosure = "low"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO campaigns (id, name, state, mode, disclosure, window_open_at, window_close_at, max_teams, reset_max, reset_cooldown_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO NOTHING
	`, c.ID, c.Name, string(c.State), string(c.Mode), disclosure, c.WindowOpenAt, c.WindowCloseAt, c.MaxTeams, c.ResetMax, c.ResetCooldownSeconds); err != nil {
		return fmt.Errorf("postgres: insert campaign %s: %w", c.ID, err)
	}

	for _, team := range commit.Teams {
		if _, err := tx.Exec(ctx, `
			INSERT INTO campaign_teams (campaign_id, team_id, name)
			VALUES ($1, $2, $3)
			ON CONFLICT (campaign_id, team_id) DO NOTHING
		`, c.ID, team.ID, team.Name); err != nil {
			return fmt.Errorf("postgres: insert team %s: %w", team.ID, err)
		}
	}

	// Deletion locks revisions in ID order. Acquire the same order before
	// inserts take FK locks, while keeping the caller's display order below.
	revisionIDs := make([]string, 0, len(commit.Scenarios))
	for _, sc := range commit.Scenarios {
		revisionIDs = append(revisionIDs, sc.RevisionID)
	}
	if _, err := queryRevisionIDs(ctx, tx, `SELECT revision_id FROM scenarios
		WHERE revision_id = ANY($1) ORDER BY revision_id FOR KEY SHARE`, revisionIDs); err != nil {
		return fmt.Errorf("postgres: lock campaign scenarios: %w", err)
	}

	for ordinal, sc := range commit.Scenarios {
		if _, err := tx.Exec(ctx, `
			INSERT INTO campaign_scenarios (campaign_id, revision_id, display_name, ordinal)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (campaign_id, revision_id) DO NOTHING
		`, c.ID, sc.RevisionID, sc.DisplayName, ordinal); err != nil {
			return fmt.Errorf("postgres: insert scenario %s: %w", sc.RevisionID, err)
		}
	}

	for _, ac := range commit.Assignments {
		a := ac.Assignment
		flagsJSON, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO assignments
				(id, campaign_id, team_id, revision_id, sysbox_revision, canary_variable,
				 topology_name, inputs_digest, ready_deadline_at, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`,
			a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.SysboxRevision,
			flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active,
		); err != nil {
			return fmt.Errorf("postgres: insert assignment %s: %w", a.ID, err)
		}

		// A scenario that declared no flags has no canary rows: there is no
		// variable to inject and no value to verify, so an empty-key row would
		// be a lie the verify-flag search would have to ignore.
		if err := persistOffensiveMatch(ctx, tx, a); err != nil {
			return err
		}
		if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
			return err
		}
		for _, cc := range ac.FlagInstances {
			if !cc.IsCurrent(a.ID, a.Generation, cc.ObjectiveKey) {
				return fmt.Errorf("invalid assignment flag instance")
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flag_instances (assignment_id, generation, objective_key, derivation_version, digest)
				VALUES ($1, $4, $2, 'generation-v1', $3)
				ON CONFLICT (assignment_id, generation, objective_key) DO NOTHING
			`, a.ID, cc.ObjectiveKey, string(cc.Digest), a.Generation); err != nil {
				return fmt.Errorf("postgres: insert canary for assignment %s: %w", a.ID, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit campaign %s: %w", c.ID, err)
	}
	return nil
}

// AddTeam inserts one team and its assignments + flag instances in one transaction,
// idempotently, under the campaign capacity/lifecycle lock.
func (s *CampaignRepository) AddTeam(ctx context.Context, campaignID string, team buildcampaign.TeamSnapshot, assignments []buildcampaign.AssignmentCommit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin add team: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// Campaign lock precedes team/assignment locks and serializes capacity with
	// concurrent enrollment and campaign closure. Retry of the same team is free.
	var state, mode string
	var maxTeams, maxActive int
	if err := tx.QueryRow(ctx, `SELECT state,max_teams,mode,max_active_per_team FROM campaigns WHERE id=$1 FOR UPDATE`, campaignID).Scan(&state, &maxTeams, &mode, &maxActive); err != nil {
		return err
	}
	if state != "committed" && state != "open" {
		return fmt.Errorf("%w: campaign does not accept enrollment", buildcampaign.ErrInvalidCampaign)
	}
	var exists bool
	var count int
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2), (SELECT count(*) FROM campaign_teams WHERE campaign_id=$1)`, campaignID, team.ID).Scan(&exists, &count); err != nil {
		return err
	}
	if !exists && maxTeams > 0 && count >= maxTeams {
		return buildcampaign.ErrTeamLimit
	}
	for _, ac := range assignments {
		if ac.Assignment.CampaignID != campaignID || ac.Assignment.TeamID != team.ID {
			return fmt.Errorf("%w: enrollment assignment ownership mismatch", buildcampaign.ErrInvalidCampaign)
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO campaign_teams (campaign_id, team_id, name, invited_student_id, invited_issuer, member_user_id)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''),
		    (SELECT user_id FROM oidc_identities WHERE issuer=$5 AND student_id=$4))
		ON CONFLICT (campaign_id, team_id) DO NOTHING
	`, campaignID, team.ID, team.Name, team.StudentID, team.Issuer); err != nil {
		return fmt.Errorf("postgres: insert team %s: %w", team.ID, err)
	}
	matchGroupID := campaign.DeriveMatchGroupID(campaignID, team.ID)
	if mode == string(campaign.ModeOffensive) {
		if _, err := tx.Exec(ctx, `
		INSERT INTO match_groups (id,campaign_id,red_team_id,max_active_environments)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (id) DO NOTHING
	`, matchGroupID, campaignID, team.ID, maxActive); err != nil {
			return fmt.Errorf("postgres: insert match group %s: %w", matchGroupID, err)
		}
	}

	for _, ac := range assignments {
		a := ac.Assignment
		flagsJSON, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO assignments
				(id, campaign_id, team_id, revision_id, sysbox_revision, canary_variable,
				 topology_name, inputs_digest, ready_deadline_at, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`,
			a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.SysboxRevision,
			flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active,
		); err != nil {
			return fmt.Errorf("postgres: insert assignment %s: %w", a.ID, err)
		}

		if err := persistOffensiveMatch(ctx, tx, a); err != nil {
			return err
		}
		var ordinal int
		if err := tx.QueryRow(ctx, `SELECT ordinal FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`, campaignID, a.ScenarioRevisionID).Scan(&ordinal); err != nil {
			return fmt.Errorf("postgres: scenario ordinal %s: %w", a.ScenarioRevisionID, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO match_group_environments (match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
			VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (assignment_id) DO NOTHING
		`, matchGroupID, campaignID, a.ID, a.ScenarioRevisionID, ordinal); err != nil {
			return fmt.Errorf("postgres: link assignment %s to match group: %w", a.ID, err)
		}
		if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
			return err
		}
		for _, cc := range ac.FlagInstances {
			if !cc.IsCurrent(a.ID, a.Generation, cc.ObjectiveKey) {
				return fmt.Errorf("invalid assignment flag instance")
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flag_instances (assignment_id, generation, objective_key, derivation_version, digest)
				VALUES ($1, $4, $2, 'generation-v1', $3)
				ON CONFLICT (assignment_id, generation, objective_key) DO NOTHING
			`, a.ID, cc.ObjectiveKey, string(cc.Digest), a.Generation); err != nil {
				return fmt.Errorf("postgres: insert canary for assignment %s: %w", a.ID, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit add team %s: %w", team.ID, err)
	}
	return nil
}

// TeamState returns the campaign's team cap, current team count, and window
// close. A missing campaign surfaces as query.ErrNotFound.
func (s *CampaignRepository) TeamState(ctx context.Context, campaignID string) (buildcampaign.TeamState, error) {
	var state buildcampaign.TeamState
	err := s.pool.QueryRow(ctx, `
		SELECT max_active_per_team, mode, window_close_at
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&state.MaxActivePerTeam, &state.Mode, &state.WindowCloseAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.TeamState{}, query.ErrNotFound
	}
	if err != nil {
		return buildcampaign.TeamState{}, fmt.Errorf("postgres: team state %s: %w", campaignID, err)
	}
	return state, nil
}

// ExistingTeamID resolves a roster identity to its stable internal team ID.
func (s *CampaignRepository) ExistingTeamID(ctx context.Context, campaignID, issuer, studentID string) (string, bool, error) {
	var teamID string
	err := s.pool.QueryRow(ctx, `
		SELECT team_id FROM campaign_teams
		WHERE campaign_id=$1 AND invited_issuer=$2 AND invited_student_id=$3
	`, campaignID, issuer, studentID).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("postgres: lookup external team %s: %w", studentID, err)
	}
	return teamID, true, nil
}

// ScenarioSnapshots returns the campaign's frozen scenario snapshots in
// presentation order.
func (s *CampaignRepository) ScenarioSnapshots(ctx context.Context, campaignID string) ([]buildcampaign.ScenarioSnapshot, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT revision_id, display_name
		FROM campaign_scenarios
		WHERE campaign_id = $1
		ORDER BY ordinal
	`, campaignID)
	if err != nil {
		return nil, fmt.Errorf("postgres: scenario snapshots %s: %w", campaignID, err)
	}
	defer rows.Close()

	var out []buildcampaign.ScenarioSnapshot
	for rows.Next() {
		var s buildcampaign.ScenarioSnapshot
		if err := rows.Scan(&s.RevisionID, &s.DisplayName); err != nil {
			return nil, fmt.Errorf("postgres: scan scenario snapshot: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate scenario snapshots: %w", err)
	}
	return out, nil
}
