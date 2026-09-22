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
// CampaignRepository is separate from Store: the access flow asks its own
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
func (s *AccessStore) GetAssignment(ctx context.Context, id string) (campaign.Assignment, error) {
	row, err := NewAssignmentRepository(s.pool).GetAssignment(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return campaign.Assignment{}, campaign.ErrNotFound
	}
	return row.Assignment, err
}
func (s *AccessStore) GetCampaignState(ctx context.Context, id string) (campaign.Campaign, error) {
	c, _, err := NewCampaignRepository(s.pool).GetCampaign(ctx, id)
	return c, err
}

// SaveLease inserts one lease row. The peer_id is freshly generated on every
// grant, so a new grant is a new row, never an UPDATE — revoking the previous
// grant is RevokeLease's job, and a grant never silently overwrites a prior
// one.
func (s *AccessStore) SaveLease(ctx context.Context, lease coreaccess.AccessLease) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO access_leases (assignment_id, peer_id, granted_at, expires_at)
		VALUES ($1, $2, $3, $4)
	`, lease.AssignmentID, lease.PeerID, lease.GrantedAt, lease.ExpiresAt)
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
func (s *AccessStore) RevokeLease(ctx context.Context, assignmentID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND revoked_at IS NULL RETURNING peer_id`, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("postgres: revoke lease %s: %w", assignmentID, err)
	}
	defer rows.Close()
	peers := []string{}
	for rows.Next() {
		var peer string
		if err := rows.Scan(&peer); err != nil {
			return nil, err
		}
		peers = append(peers, peer)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM provisioned_packages WHERE assignment_id=$1`, assignmentID)
	return peers, err
}

func (s *AccessStore) MarkDeregistered(ctx context.Context, peerIDs []string) error {
	if len(peerIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE access_leases SET deregistered_at=COALESCE(deregistered_at,now()) WHERE peer_id = ANY($1)`, peerIDs)
	return err
}
func (s *AccessStore) PendingDeregistration(ctx context.Context) ([]coreaccess.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT assignment_id,peer_id,granted_at,expires_at,revoked_at,deregistered_at FROM access_leases WHERE revoked_at IS NOT NULL AND deregistered_at IS NULL LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []coreaccess.AccessLease{}
	for rows.Next() {
		var l coreaccess.AccessLease
		var revoked, deregistered *time.Time
		if err := rows.Scan(&l.AssignmentID, &l.PeerID, &l.GrantedAt, &l.ExpiresAt, &revoked, &deregistered); err != nil {
			return nil, err
		}
		if revoked != nil {
			l.RevokedAt = *revoked
		}
		if deregistered != nil {
			l.DeregisteredAt = *deregistered
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *AccessStore) ExpiredAssignments(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT assignment_id FROM access_leases WHERE revoked_at IS NULL AND expires_at <= $1`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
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
