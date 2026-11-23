package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	if errors.Is(err, query.ErrNotFound) {
		return campaign.Assignment{}, campaign.ErrNotFound
	}
	return row.Assignment, err
}
func (s *AccessStore) GetCampaignState(ctx context.Context, id string) (campaign.Campaign, error) {
	c, _, err := NewCampaignRepository(s.pool).GetCampaign(ctx, id)
	return c, err
}

// ReserveLease atomically records a new peer and claims an unoccupied address.
// Revocation alone does not release the slot: deregistration must be confirmed.
func (s *AccessStore) ReserveLease(ctx context.Context, lease coreaccess.AccessLease) (coreaccess.AccessLease, error) {
	if lease.AssignmentID == "" || lease.PeerID == "" || lease.Generation < 0 || len(lease.DestinationCIDRs) == 0 || !lease.ExpiresAt.After(lease.GrantedAt) {
		return lease, fmt.Errorf("postgres: invalid access lease")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return lease, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(2026092901)); err != nil {
		return lease, err
	}
	if err = lockAssignmentLifecycle(ctx, tx, lease.AssignmentID); err != nil {
		return lease, err
	}
	if err = requireRelease(ctx, tx, lease.AssignmentID); err != nil {
		return lease, err
	}
	var allowed bool
	if err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM assignments AS a
			JOIN campaigns AS c ON c.id = a.campaign_id
			WHERE a.id=$1 AND a.generation=$2 AND a.active AND a.outcome='ready' AND NOT a.suspend_pending AND c.state='open' AND c.window_close_at>clock_timestamp()
		)
	`, lease.AssignmentID, lease.Generation).Scan(&allowed); err != nil {
		return lease, err
	}
	if !allowed {
		return lease, appaccess.ErrNotReady
	}
	var slot int
	err = tx.QueryRow(ctx, `SELECT candidate FROM generate_series(2,254) candidate
 WHERE NOT EXISTS(SELECT 1 FROM access_leases WHERE deregistered_at IS NULL AND tunnel_ip=inet '100.64.0.0'+candidate)
 ORDER BY candidate LIMIT 1`).Scan(&slot)
	if errors.Is(err, pgx.ErrNoRows) {
		return lease, appaccess.ErrAddressExhausted
	}
	if err != nil {
		return lease, err
	}
	lease.TunnelIP = fmt.Sprintf("100.64.0.%d", slot)
	_, err = tx.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,tunnel_ip,generation,destination_cidrs,topology,agent_id,gateway_id,gateway_url,gateway_endpoint)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, lease.AssignmentID, lease.PeerID, lease.GrantedAt, lease.ExpiresAt, lease.TunnelIP, lease.Generation, lease.DestinationCIDRs, lease.Topology, lease.Worker, lease.GatewayID, lease.GatewayURL, lease.GatewayEndpoint)
	if err != nil {
		return lease, err
	}
	if err = tx.Commit(ctx); err != nil {
		return lease, err
	}
	return lease, nil
}

func (s *AccessStore) RevokePeer(ctx context.Context, peerID string) error {
	_, err := s.pool.Exec(ctx, "UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE peer_id=$1 AND deregistered_at IS NULL", peerID)
	return err
}

// RevokeLease atomically revokes leases and invalidates the cached package.
// Repeated calls return unconfirmed peers until deletion has been acknowledged.
func (s *AccessStore) RevokeLease(ctx context.Context, assignmentID string) ([]string, error) {
	return s.revokeLease(ctx, assignmentID, "TRUE")
}

// RevokeLeaseForReset is RevokeLease for the reset barrier: it returns the peers the reset must see confirmed
// deleted, which leaves out those of a generation whose residue an administrator has acknowledged. Those are
// revoked all the same and stay unconfirmed until the worker's gateway confirms them.
func (s *AccessStore) RevokeLeaseForReset(ctx context.Context, assignmentID string) ([]string, error) {
	return s.revokeLease(ctx, assignmentID, notStrandedLease)
}

func (s *AccessStore) revokeLease(ctx context.Context, assignmentID, confirm string) ([]string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=$1 AND deregistered_at IS NULL", assignmentID); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT l.peer_id FROM access_leases l WHERE l.assignment_id=$1 AND l.deregistered_at IS NULL AND "+confirm, assignmentID)
	if err != nil {
		return nil, err
	}
	peers := []string{}
	for rows.Next() {
		var peer string
		if err = rows.Scan(&peer); err != nil {
			rows.Close()
			return nil, err
		}
		peers = append(peers, peer)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, "DELETE FROM provisioned_packages WHERE assignment_id=$1", assignmentID); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return peers, nil
}

func (s *AccessStore) MarkDeregistered(ctx context.Context, peerIDs []string) error {
	if len(peerIDs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE access_leases SET deregistered_at=COALESCE(deregistered_at,now()) WHERE peer_id = ANY($1) AND revoked_at IS NOT NULL`, peerIDs)
	return err
}
func (s *AccessStore) PendingDeregistration(ctx context.Context) ([]coreaccess.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT assignment_id,peer_id,granted_at,expires_at,revoked_at,deregistered_at FROM access_leases WHERE revoked_at IS NOT NULL AND deregistered_at IS NULL ORDER BY granted_at,peer_id`)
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

// ReadLease reads the active (non-revoked) lease back, or query.ErrNotFound when
// none exists. It is used by tests to assert a grant round-trips; the access
// use case itself only ever writes and never reads back.
func (s *AccessStore) ReadLease(ctx context.Context, assignmentID string) (coreaccess.AccessLease, error) {
	var (
		lease     coreaccess.AccessLease
		revokedAt *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT assignment_id, peer_id, granted_at, revoked_at, host(tunnel_ip), generation, destination_cidrs, expires_at
		FROM access_leases
		WHERE assignment_id = $1 AND revoked_at IS NULL
		ORDER BY granted_at DESC
		LIMIT 1
	`, assignmentID).Scan(&lease.AssignmentID, &lease.PeerID, &lease.GrantedAt, &revokedAt, &lease.TunnelIP, &lease.Generation, &lease.DestinationCIDRs, &lease.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return coreaccess.AccessLease{}, query.ErrNotFound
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
