package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

// CampaignStore is the write half of the build use case: it commits a whole
// campaign — campaign, team and scenario snapshots, assignments, and canaries —
// in one transaction. It is deliberately separate from Store (the reconcile
// assignment store) and Reader (the HTTP read path), the same way ScenarioStore
// is: committing a campaign is a different concern from converging assignments
// or projecting readiness.
type CampaignStore struct {
	pool *pgxpool.Pool
}

// NewCampaignStore builds a CampaignStore over an already-connected pool.
func NewCampaignStore(pool *pgxpool.Pool) *CampaignStore {
	return &CampaignStore{pool: pool}
}

// Compile-time assertion that CampaignStore satisfies the buildcampaign port.
var _ buildcampaign.CampaignStore = (*CampaignStore)(nil)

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
func (s *CampaignStore) CommitCampaign(ctx context.Context, commit buildcampaign.CampaignCommit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin campaign commit: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after a committed tx is a documented no-op

	c := commit.Campaign
	if _, err := tx.Exec(ctx, `
		INSERT INTO campaigns (id, name, state, disclosure, window_open_at, window_close_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO NOTHING
	`, c.ID, c.Name, string(c.State), c.Disclosure, c.WindowOpenAt, c.WindowCloseAt); err != nil {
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
				 topology_name, inputs_digest, ready_deadline_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (id) DO NOTHING
		`,
			a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.SysboxRevision,
			flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt,
		); err != nil {
			return fmt.Errorf("postgres: insert assignment %s: %w", a.ID, err)
		}

		// A scenario that declared no flags has no canary rows: there is no
		// variable to inject and no value to verify, so an empty-key row would
		// be a lie the verify-flag search would have to ignore.
		for _, cc := range ac.Canaries {
			if _, err := tx.Exec(ctx, `
				INSERT INTO canaries (assignment_id, key, digest)
				VALUES ($1, $2, $3)
				ON CONFLICT (assignment_id, key) DO NOTHING
			`, a.ID, cc.Key, string(cc.Digest)); err != nil {
				return fmt.Errorf("postgres: insert canary for assignment %s: %w", a.ID, err)
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit campaign %s: %w", c.ID, err)
	}
	return nil
}
