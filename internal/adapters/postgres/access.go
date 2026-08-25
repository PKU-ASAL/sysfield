package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) CreateAccessLease(ctx context.Context, lease access.AccessLease) error {
	v := lease.Snapshot()
	_, err := s.pool.Exec(ctx, `INSERT INTO access_leases (id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6::inet,$7::cidr,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.SandboxID, v.SandboxGeneration, v.ClientPublicKey, v.KeyFingerprint, v.ClientAddress.String(), v.SandboxCIDR.String(), v.State, v.ExpiresAt, v.RevokedAt, v.HelperOperation, v.Version, v.CreatedAt, v.UpdatedAt)
	if err != nil {
		return mapError(err)
	}
	return nil
}

func (s *Store) CreateAccessLeaseWithIntent(ctx context.Context, lease access.AccessLease, job access.AccessJob) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	v := lease.Snapshot()
	if _, err = tx.Exec(ctx, `INSERT INTO access_leases (id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6::inet,$7::cidr,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.SandboxID, v.SandboxGeneration, v.ClientPublicKey, v.KeyFingerprint, v.ClientAddress.String(), v.SandboxCIDR.String(), v.State, v.ExpiresAt, v.RevokedAt, v.HelperOperation, v.Version, v.CreatedAt, v.UpdatedAt); err != nil {
		return mapError(err)
	}
	intent := job.Intent()
	if _, err = tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,$2,$3,now())`, intent.Key, intent.Type, intent.Payload); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}
func (s *Store) GetAccessLease(ctx context.Context, id string) (access.AccessLease, error) {
	return scanAccessLease(s.pool.QueryRow(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,host(client_address),sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE id=$1`, id))
}
func (s *Store) UpdateAccessLease(ctx context.Context, lease access.AccessLease, expected int64) error {
	v := lease.Snapshot()
	tag, err := s.pool.Exec(ctx, `UPDATE access_leases SET state=$1,revoked_at=$2,helper_operation=$3,version=$4,updated_at=$5 WHERE id=$6 AND version=$7`, v.State, v.RevokedAt, v.HelperOperation, v.Version, v.UpdatedAt, v.ID, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	return nil
}
func (s *Store) ListAccessLeasesForSandbox(ctx context.Context, id string, generation int64) ([]access.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,host(client_address),sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE sandbox_id=$1 AND sandbox_generation=$2 ORDER BY id`, id, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []access.AccessLease
	for rows.Next() {
		v, e := scanAccessLease(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const listExpiredAccessLeasesQuery = `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,host(client_address),sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at
	FROM access_leases
	WHERE expires_at <= $1
	  AND state IN ('requested','configuring','active','revoking','failed')
	  AND (expires_at,id) > ($2,$3)
	ORDER BY expires_at,id
	LIMIT $4`

func (s *Store) ListExpiredAccessLeases(ctx context.Context, now, afterExpiresAt time.Time, afterID string, limit int) ([]access.AccessLease, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, listExpiredAccessLeasesQuery, now, afterExpiresAt, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []access.AccessLease
	for rows.Next() {
		v, e := scanAccessLease(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

const listActiveAccessLeasesQuery = `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,host(client_address),sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at
	FROM access_leases
	WHERE state='active'
	  AND expires_at > now()
	  AND id > $1
	ORDER BY id
	LIMIT $2`

func (s *Store) ListActiveAccessLeases(ctx context.Context, afterID string, limit int) ([]access.AccessLease, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, listActiveAccessLeasesQuery, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []access.AccessLease
	for rows.Next() {
		lease, scanErr := scanAccessLease(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, lease)
	}
	return out, rows.Err()
}

func (s *Store) RequestAccessLeaseRevoke(ctx context.Context, leaseID string) (access.AccessLease, error) {
	if leaseID == "" {
		return access.AccessLease{}, sandbox.ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return access.AccessLease{}, err
	}
	defer tx.Rollback(ctx)
	lease, err := requestAccessLeaseRevokeTx(ctx, tx, leaseID)
	if err != nil {
		return lease, err
	}
	if err = tx.Commit(ctx); err != nil {
		return lease, err
	}
	return lease, nil
}

func requestAccessLeaseRevokeTx(ctx context.Context, tx pgx.Tx, leaseID string) (access.AccessLease, error) {
	lease, err := scanAccessLease(tx.QueryRow(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,host(client_address),sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE id=$1 FOR UPDATE`, leaseID))
	if err != nil {
		return lease, err
	}
	previousState := lease.State()
	if lease.State() != access.AccessRevoking && lease.State() != access.AccessRevoked {
		expected := lease.Version()
		if err = lease.BeginRevoke(); err != nil {
			return lease, err
		}
		v := lease.Snapshot()
		tag, updateErr := tx.Exec(ctx, `UPDATE access_leases SET state=$1,revoked_at=$2,helper_operation=$3,version=$4,updated_at=$5 WHERE id=$6 AND version=$7`, v.State, v.RevokedAt, v.HelperOperation, v.Version, v.UpdatedAt, v.ID, expected)
		if updateErr != nil {
			return lease, mapError(updateErr)
		}
		if tag.RowsAffected() == 0 {
			return lease, sandbox.ErrConflict
		}
	}
	payload, err := json.Marshal(access.AccessJob{LeaseID: leaseID})
	if err != nil {
		return lease, err
	}
	if previousState == access.AccessFailed {
		_, err = tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'access_revoke',$2,now())
			ON CONFLICT (job_key) DO UPDATE SET payload=EXCLUDED.payload,created_at=EXCLUDED.created_at,claimed_until=NULL,claim_token=NULL,dispatched_at=NULL,failed_at=NULL,error=NULL`, "access_revoke:"+leaseID, payload)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'access_revoke',$2,now()) ON CONFLICT (job_key) DO NOTHING`, "access_revoke:"+leaseID, payload)
	}
	if err != nil {
		return lease, mapError(err)
	}
	return lease, nil
}

type accessScanner interface{ Scan(...any) error }

func scanAccessLease(row accessScanner) (access.AccessLease, error) {
	var s access.AccessLeaseSnapshot
	var addr, cidr string
	if err := row.Scan(&s.ID, &s.SandboxID, &s.SandboxGeneration, &s.ClientPublicKey, &s.KeyFingerprint, &addr, &cidr, &s.State, &s.ExpiresAt, &s.RevokedAt, &s.HelperOperation, &s.Version, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return access.AccessLease{}, mapError(err)
	}
	var err error
	s.ClientAddress, err = netip.ParseAddr(addr)
	if err != nil {
		return access.AccessLease{}, fmt.Errorf("parse client address: %w", err)
	}
	s.SandboxCIDR, err = netip.ParsePrefix(cidr)
	if err != nil {
		return access.AccessLease{}, fmt.Errorf("parse sandbox cidr: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.UpdatedAt = s.UpdatedAt.UTC()
	if s.ExpiresAt.IsZero() {
		s.ExpiresAt = time.Unix(0, 0)
	}
	return access.RehydrateAccessLease(s)
}

var _ access.AccessLeaseRepository = (*Store)(nil)
var _ access.ActiveAccessLeaseRepository = (*Store)(nil)
var _ access.AccessLeaseRequestStore = (*Store)(nil)
var _ access.AccessLeaseRevokeStore = (*Store)(nil)
