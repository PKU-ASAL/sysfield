package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	scoring "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
)

// CampaignRepository is the read/state-write half of the archive use case. It
// is deliberately separate from CampaignRepository (the build use case's whole-
// roster commit) and Reader (the HTTP read path): moving one campaign's state
// machine forward under an optimistic version check is a different concern
// from committing a roster or projecting readiness.
// GetCampaign reads one campaign's state, name, window and version back,
// returning campaign.ErrNotFound when no such row exists — the core-level
// sentinel, so any app-layer use case can recognise a missing campaign without
// importing this adapter.
func (s *CampaignRepository) GetCampaign(ctx context.Context, campaignID string) (campaign.Campaign, int64, error) {
	var (
		c           campaign.Campaign
		version     int64
		state, mode string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, state, mode, disclosure, window_open_at, window_close_at, max_teams, reset_max, reset_cooldown_seconds, version, scoring_policy
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&c.ID, &c.Name, &state, &mode, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt, &c.MaxTeams, &c.ResetMax, &c.ResetCooldownSeconds, &version, &c.ScoringPolicy)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Campaign{}, 0, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Campaign{}, 0, fmt.Errorf("postgres: get campaign %s: %w", campaignID, err)
	}
	c.State = campaign.State(state)
	c.Mode = campaign.Mode(mode)
	c.Version = version
	return c, version, nil
}

// UpdateCampaignState is a conditional UPDATE on the campaign's version: the
// state moves only when the row still carries the version the caller read, so
// two concurrent archivists cannot both advance it. ok=false means another
// writer changed the row first (not an error).
func (s *CampaignRepository) UpdateCampaignState(ctx context.Context, campaignID string, to campaign.State, expectedVersion int64) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		UPDATE campaigns
		SET state = $2, version = version + 1
		WHERE id = $1 AND version = $3
	`, campaignID, string(to), expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: update campaign %s state: %w", campaignID, err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if to == campaign.StateArchived {
		if _, err = tx.Exec(ctx, `UPDATE assignments SET intent_revision=intent_revision+1,version=version+1 WHERE campaign_id=$1`, campaignID); err != nil {
			return false, err
		}
		if _, err = tx.Exec(ctx, `UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id IN (SELECT id FROM assignments WHERE campaign_id=$1) AND deregistered_at IS NULL`, campaignID); err != nil {
			return false, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM provisioned_packages WHERE assignment_id IN (SELECT id FROM assignments WHERE campaign_id=$1)`, campaignID); err != nil {
			return false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// OpenCampaign makes the lifecycle transition and starts readiness clocks in
// one statement. Only active, non-terminal assignments are re-armed; inactive
// assignments receive a fresh deadline when a contestant activates them.
func (s *CampaignRepository) OpenCampaign(ctx context.Context, campaignID string, expectedVersion int64, readyDeadline time.Time, policies ...scoring.Policy) (bool, error) {
	policy := scoring.Policy{}
	if len(policies) > 1 {
		return false, scoring.ErrInvalidEvent
	}
	if len(policies) == 1 {
		policy = policies[0]
	}
	policy, err := policy.Normalize()
	if err != nil {
		return false, err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return false, err
	}
	var opened bool
	err = s.pool.QueryRow(ctx, `
		WITH opened AS (
			UPDATE campaigns
			SET state = 'open', version = version + 1, scoring_policy=$4::jsonb
			WHERE id = $1 AND version = $2 AND state = 'committed'
			RETURNING id, window_close_at
		), rearmed AS (
			UPDATE assignments AS a
			SET ready_deadline_at = LEAST($3, opened.window_close_at), version = version + 1
			FROM opened
			WHERE a.campaign_id = opened.id AND a.active AND a.outcome IS NULL
			RETURNING a.id
		)
		SELECT EXISTS(SELECT 1 FROM opened)
	`, campaignID, expectedVersion, readyDeadline, raw).Scan(&opened)
	if err != nil {
		return false, fmt.Errorf("postgres: open campaign %s: %w", campaignID, err)
	}
	return opened, nil
}

// FindExpiredCampaigns atomically archives started, closed, or never-started campaigns whose configured
// window has ended. It returns the campaign IDs changed in this pass; the
// reconciler will clean their assignments on its next round.
func (s *CampaignRepository) FindExpiredCampaigns(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
  SELECT id FROM campaigns WHERE state IN ('open','closed','committed') AND window_close_at <= $1 ORDER BY id`, now)
	if err != nil {
		return nil, fmt.Errorf("postgres: archive expired campaigns: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
