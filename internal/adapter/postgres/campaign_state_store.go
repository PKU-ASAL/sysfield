package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/app/archive"
	"github.com/pku-asal/cyberfield/internal/app/open"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// CampaignStateStore is the read/state-write half of the archive use case. It
// is deliberately separate from CampaignStore (the build use case's whole-
// roster commit) and Reader (the HTTP read path): moving one campaign's state
// machine forward under an optimistic version check is a different concern
// from committing a roster or projecting readiness.
type CampaignStateStore struct {
	pool *pgxpool.Pool
}

// NewCampaignStateStore builds a CampaignStateStore over an already-connected
// pool.
func NewCampaignStateStore(pool *pgxpool.Pool) *CampaignStateStore {
	return &CampaignStateStore{pool: pool}
}

// Compile-time assertions that CampaignStateStore satisfies both archive ports
// declared in internal/app/archive and both open ports declared in
// internal/app/open. A failure to compile is a build break, not a test failure
// someone could skip past.
var (
	_ archive.CampaignCatalog    = (*CampaignStateStore)(nil)
	_ archive.CampaignStateStore = (*CampaignStateStore)(nil)
	_ open.CampaignCatalog       = (*CampaignStateStore)(nil)
	_ open.CampaignStateStore    = (*CampaignStateStore)(nil)
)

// GetCampaign reads one campaign's state, name, window and version back,
// returning campaign.ErrNotFound when no such row exists — the core-level
// sentinel, so any app-layer use case can recognise a missing campaign without
// importing this adapter.
func (s *CampaignStateStore) GetCampaign(ctx context.Context, campaignID string) (campaign.Campaign, int64, error) {
	var (
		c       campaign.Campaign
		version int64
		state   string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, state, disclosure, window_open_at, window_close_at, version
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&c.ID, &c.Name, &state, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Campaign{}, 0, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Campaign{}, 0, fmt.Errorf("postgres: get campaign %s: %w", campaignID, err)
	}
	c.State = campaign.State(state)
	c.Version = version
	return c, version, nil
}

// UpdateCampaignState is a conditional UPDATE on the campaign's version: the
// state moves only when the row still carries the version the caller read, so
// two concurrent archivists cannot both advance it. ok=false means another
// writer changed the row first (not an error).
func (s *CampaignStateStore) UpdateCampaignState(ctx context.Context, campaignID string, to campaign.State, expectedVersion int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		SET state = $2, version = version + 1
		WHERE id = $1 AND version = $3
	`, campaignID, string(to), expectedVersion)
	if err != nil {
		return false, fmt.Errorf("postgres: update campaign %s state: %w", campaignID, err)
	}
	return tag.RowsAffected() == 1, nil
}

// ArchiveExpiredOpen atomically archives started, closed, or never-started campaigns whose configured
// window has ended. It returns the campaign IDs changed in this pass; the
// reconciler will clean their assignments on its next round.
func (s *CampaignStateStore) ArchiveExpiredOpen(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
  UPDATE campaigns SET state = 'archived', version = version + 1
  WHERE state IN ('open','closed','committed') AND window_close_at <= $1
  RETURNING id`, now)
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
