package postgres

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core"
	"net/netip"
	"time"
)

func (s *Store) CreateAccessLease(ctx context.Context, lease core.AccessLease) error {
	v := lease.Snapshot()
	_, err := s.pool.Exec(ctx, `INSERT INTO access_leases (id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6::inet,$7::cidr,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.SandboxID, v.SandboxGeneration, v.ClientPublicKey, v.KeyFingerprint, v.ClientAddress.String(), v.SandboxCIDR.String(), v.State, v.ExpiresAt, v.RevokedAt, v.HelperOperation, v.Version, v.CreatedAt, v.UpdatedAt)
	if err != nil {
		return mapError(err)
	}
	return nil
}
func (s *Store) GetAccessLease(ctx context.Context, id string) (core.AccessLease, error) {
	return scanAccessLease(s.pool.QueryRow(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address::text,sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE id=$1`, id))
}
func (s *Store) UpdateAccessLease(ctx context.Context, lease core.AccessLease, expected int64) error {
	v := lease.Snapshot()
	tag, err := s.pool.Exec(ctx, `UPDATE access_leases SET state=$1,revoked_at=$2,helper_operation=$3,version=$4,updated_at=$5 WHERE id=$6 AND version=$7`, v.State, v.RevokedAt, v.HelperOperation, v.Version, v.UpdatedAt, v.ID, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return core.ErrConflict
	}
	return nil
}
func (s *Store) ListAccessLeasesForSandbox(ctx context.Context, id string, generation int64) ([]core.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address::text,sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE sandbox_id=$1 AND sandbox_generation=$2 ORDER BY id`, id, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.AccessLease
	for rows.Next() {
		v, e := scanAccessLease(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s *Store) ListExpiredAccessLeases(ctx context.Context, now time.Time, limit int) ([]core.AccessLease, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address::text,sandbox_cidr::text,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at FROM access_leases WHERE expires_at <= $1 AND state IN ('requested','configuring','active','revoking') ORDER BY expires_at,id LIMIT $2`, now, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.AccessLease
	for rows.Next() {
		v, e := scanAccessLease(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

type accessScanner interface{ Scan(...any) error }

func scanAccessLease(row accessScanner) (core.AccessLease, error) {
	var s core.AccessLeaseSnapshot
	var addr, cidr string
	if err := row.Scan(&s.ID, &s.SandboxID, &s.SandboxGeneration, &s.ClientPublicKey, &s.KeyFingerprint, &addr, &cidr, &s.State, &s.ExpiresAt, &s.RevokedAt, &s.HelperOperation, &s.Version, &s.CreatedAt, &s.UpdatedAt); err != nil {
		return core.AccessLease{}, mapError(err)
	}
	var err error
	s.ClientAddress, err = netip.ParseAddr(addr)
	if err != nil {
		return core.AccessLease{}, fmt.Errorf("parse client address: %w", err)
	}
	s.SandboxCIDR, err = netip.ParsePrefix(cidr)
	if err != nil {
		return core.AccessLease{}, fmt.Errorf("parse sandbox cidr: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.UpdatedAt = s.UpdatedAt.UTC()
	if s.ExpiresAt.IsZero() {
		s.ExpiresAt = time.Unix(0, 0)
	}
	return core.RehydrateAccessLease(s)
}

var _ core.AccessLeaseRepository = (*Store)(nil)
