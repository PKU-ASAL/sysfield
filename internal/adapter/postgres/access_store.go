package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// AccessStore backs the whole access use case: it reads the assignment and the
// campaign state the grant flow gates on, and persists the lease record the
// grant/revoke flow writes. It is deliberately separate from Reader (the HTTP
// read path) and Store (the reconcile assignment store) for the same reason
// CampaignStateStore is separate from Store: the access flow asks its own
// questions and writes its own rows.
type AccessStore struct {
	pool *pgxpool.Pool
}

// NewAccessStore builds an AccessStore over an already-connected pool.
func NewAccessStore(pool *pgxpool.Pool) *AccessStore {
	return &AccessStore{pool: pool}
}

// Compile-time assertions that AccessStore satisfies all three access ports
// declared in internal/app/access. A failure to compile is a build break, not
// a test failure someone could skip past.
var (
	_ appaccess.AssignmentReader    = (*AccessStore)(nil)
	_ appaccess.CampaignStateReader = (*AccessStore)(nil)
	_ appaccess.AccessLeaseStore    = (*AccessStore)(nil)
)

// GetAssignment reads one assignment back for the access flow. It returns the
// read-path columns only — the same shape Reader exposes — and campaign.ErrNotFound
// when no such row exists, the core-level sentinel so the use case can
// recognise a missing assignment without importing this adapter.
func (s *AccessStore) GetAssignment(ctx context.Context, assignmentID string) (campaign.Assignment, error) {
	var (
		a                     campaign.Assignment
		outcome, failureClass *string
		failureMessage        *string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, campaign_id, team_id, revision_id, outcome, failure_class, failure_message, generation
		FROM assignments
		WHERE id = $1
	`, assignmentID).Scan(
		&a.ID, &a.CampaignID, &a.TeamID, &a.ScenarioRevisionID,
		&outcome, &failureClass, &failureMessage, &a.Generation,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Assignment{}, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Assignment{}, fmt.Errorf("postgres: get assignment %s: %w", assignmentID, err)
	}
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
	return a, nil
}

// GetCampaignState reads one campaign's state and access window, returning
// campaign.ErrNotFound when no such row exists.
func (s *AccessStore) GetCampaignState(ctx context.Context, campaignID string) (campaign.Campaign, error) {
	var (
		c     campaign.Campaign
		state string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, state, disclosure, window_open_at, window_close_at
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&c.ID, &c.Name, &state, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return campaign.Campaign{}, campaign.ErrNotFound
	}
	if err != nil {
		return campaign.Campaign{}, fmt.Errorf("postgres: get campaign %s state: %w", campaignID, err)
	}
	c.State = campaign.State(state)
	return c, nil
}

// SaveLease inserts one lease row. The peer_id is freshly generated on every
// grant, so a new grant is a new row, never an UPDATE — revoking the previous
// grant is RevokeLease's job, and a grant never silently overwrites a prior
// one.
func (s *AccessStore) SaveLease(ctx context.Context, lease coreaccess.AccessLease) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO access_leases (assignment_id, peer_id, granted_at)
		VALUES ($1, $2, $3)
	`, lease.AssignmentID, lease.PeerID, lease.GrantedAt)
	if err != nil {
		return fmt.Errorf("postgres: save lease %s: %w", lease.AssignmentID, err)
	}
	return nil
}

// RevokeLease marks the active lease revoked and returns the revoked peer's
// public key, so the caller can deregister that peer from the data plane. It is
// idempotent by design: the UPDATE matches only a lease whose revoked_at is
// still NULL, so revoking an already-revoked or absent lease affects zero rows,
// returns an empty peer id, and is not an error.
func (s *AccessStore) RevokeLease(ctx context.Context, assignmentID string) (string, error) {
	var peerID string
	err := s.pool.QueryRow(ctx, `
		UPDATE access_leases
		SET revoked_at = now()
		WHERE assignment_id = $1 AND revoked_at IS NULL
		RETURNING peer_id
	`, assignmentID).Scan(&peerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("postgres: revoke lease %s: %w", assignmentID, err)
	}
	return peerID, nil
}

// ReadLease reads the active (non-revoked) lease back, or ErrNotFound when
// none exists. It is used by tests to assert a grant round-trips; the access
// use case itself only ever writes and never reads back.
func (s *AccessStore) ReadLease(ctx context.Context, assignmentID string) (coreaccess.AccessLease, error) {
	var (
		lease     coreaccess.AccessLease
		revokedAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT assignment_id, peer_id, granted_at, revoked_at
		FROM access_leases
		WHERE assignment_id = $1 AND revoked_at IS NULL
		ORDER BY granted_at DESC
		LIMIT 1
	`, assignmentID).Scan(&lease.AssignmentID, &lease.PeerID, &lease.GrantedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return coreaccess.AccessLease{}, ErrNotFound
	}
	if err != nil {
		return coreaccess.AccessLease{}, fmt.Errorf("postgres: read lease %s: %w", assignmentID, err)
	}
	lease.State = coreaccess.LeaseGranted
	if revokedAt != nil {
		lease.RevokedAt = *revokedAt
		lease.State = coreaccess.LeaseRevoked
	}
	return lease, nil
}
