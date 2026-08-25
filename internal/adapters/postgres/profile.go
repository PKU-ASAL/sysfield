package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func profileHash(token string) string {
	d := sha256.Sum256([]byte(token))
	return hex.EncodeToString(d[:])
}
func (s *Store) PutAccessProfileRecord(ctx context.Context, token, leaseID, secretRef string, expires time.Time) error {
	if token == "" || leaseID == "" || secretRef == "" || expires.IsZero() {
		return sandbox.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES($1,$2,'',$3,$4,now())`, profileHash(token), leaseID, secretRef, expires)
	return mapError(err)
}
func (s *Store) GetAccessProfileRecord(ctx context.Context, leaseID, token string, now time.Time) (string, error) {
	var ref string
	err := s.pool.QueryRow(ctx, `SELECT secret_ref FROM access_profiles WHERE token_hash=$1 AND lease_id=$2 AND consumed_at IS NULL AND expires_at>$3 AND secret_ref IS NOT NULL`, profileHash(token), leaseID, now).Scan(&ref)
	if err != nil {
		return "", mapError(err)
	}
	return ref, nil
}
func (s *Store) ConsumeAccessProfileRecordAndQueueCleanup(ctx context.Context, leaseID, token string, now time.Time) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var ref string
	err = tx.QueryRow(ctx, `UPDATE access_profiles SET consumed_at=$3
		WHERE token_hash=$1 AND lease_id=$2 AND consumed_at IS NULL AND expires_at>$3 AND secret_ref IS NOT NULL
		RETURNING secret_ref`, profileHash(token), leaseID, now).Scan(&ref)
	if err != nil {
		return "", mapError(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO access_profile_cleanups(secret_ref,lease_id) VALUES($1,$2) ON CONFLICT (secret_ref) DO NOTHING`, ref, leaseID); err != nil {
		return "", mapError(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return "", err
	}
	return ref, nil
}

func (s *Store) QueueAccessProfileCleanupsForLease(ctx context.Context, leaseID string) error {
	if leaseID == "" {
		return sandbox.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_profile_cleanups(secret_ref,lease_id)
		SELECT secret_ref,lease_id FROM access_profiles WHERE lease_id=$1 AND secret_ref IS NOT NULL
		ON CONFLICT (secret_ref) DO NOTHING`, leaseID)
	return mapError(err)
}

func (s *Store) QueueAccessProfileCleanup(ctx context.Context, cleanup access.AccessProfileCleanup) error {
	if cleanup.LeaseID == "" || cleanup.SecretRef == "" {
		return sandbox.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_profile_cleanups(secret_ref,lease_id) VALUES($1,$2) ON CONFLICT (secret_ref) DO NOTHING`, cleanup.SecretRef, cleanup.LeaseID)
	return mapError(err)
}

func (s *Store) QueueDueAccessProfileCleanups(ctx context.Context, now time.Time) error {
	if now.IsZero() {
		return sandbox.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO access_profile_cleanups(secret_ref,lease_id)
		SELECT p.secret_ref,p.lease_id
		FROM access_profiles p
		JOIN access_leases l ON l.id=p.lease_id
		WHERE p.secret_ref IS NOT NULL
		  AND (p.consumed_at IS NOT NULL OR p.expires_at <= $1 OR l.state IN ('revoking','revoked','failed'))
		ON CONFLICT (secret_ref) DO NOTHING`, now)
	return mapError(err)
}

func (s *Store) ListAccessProfileCleanups(ctx context.Context, afterRef string, limit int) ([]access.AccessProfileCleanup, error) {
	if limit < 1 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT lease_id,secret_ref FROM access_profile_cleanups WHERE secret_ref>$1 ORDER BY secret_ref LIMIT $2`, afterRef, limit)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var cleanups []access.AccessProfileCleanup
	for rows.Next() {
		var cleanup access.AccessProfileCleanup
		if err := rows.Scan(&cleanup.LeaseID, &cleanup.SecretRef); err != nil {
			return nil, mapError(err)
		}
		cleanups = append(cleanups, cleanup)
	}
	return cleanups, mapError(rows.Err())
}

func (s *Store) CompleteAccessProfileCleanup(ctx context.Context, cleanup access.AccessProfileCleanup) error {
	if cleanup.LeaseID == "" || cleanup.SecretRef == "" {
		return sandbox.ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM access_profiles WHERE lease_id=$1 AND secret_ref=$2`, cleanup.LeaseID, cleanup.SecretRef); err != nil {
		return mapError(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM access_profile_cleanups WHERE lease_id=$1 AND secret_ref=$2`, cleanup.LeaseID, cleanup.SecretRef); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

var _ access.AccessProfileRecordStore = (*Store)(nil)
