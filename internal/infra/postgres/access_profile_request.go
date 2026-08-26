package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) CreateAccessLeaseProfileWithIntent(ctx context.Context, request access.AccessLeaseProfileRequest) error {
	if err := validateAccessLeaseProfileRequest(request); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	v := request.Lease.Snapshot()
	if _, err = tx.Exec(ctx, `INSERT INTO access_leases (id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6::inet,$7::cidr,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.SandboxID, v.SandboxGeneration, v.ClientPublicKey, v.KeyFingerprint, v.ClientAddress.String(), v.SandboxCIDR.String(), v.State, v.ExpiresAt, v.RevokedAt, v.HelperOperation, v.Version, v.CreatedAt, v.UpdatedAt); err != nil {
		return mapError(err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES($1,$2,'',$3,$4,now())`, request.Profile.TokenHash, v.ID, request.Profile.SecretRef, request.Profile.ExpiresAt); err != nil {
		return mapError(err)
	}
	intent := request.Job.Intent()
	if _, err = tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,$2,$3,now())`, intent.Key, intent.Type, intent.Payload); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) GetAccessLeaseProfile(ctx context.Context, leaseID string) (access.AccessLease, access.AccessProfileMetadata, bool, error) {
	lease, err := s.GetAccessLease(ctx, leaseID)
	if err != nil {
		return access.AccessLease{}, access.AccessProfileMetadata{}, false, err
	}
	var metadata access.AccessProfileMetadata
	var consumedAt *time.Time
	err = s.pool.QueryRow(ctx, `SELECT token_hash,secret_ref,expires_at,consumed_at FROM access_profiles WHERE lease_id=$1 AND secret_ref IS NOT NULL ORDER BY created_at DESC LIMIT 1`, leaseID).Scan(&metadata.TokenHash, &metadata.SecretRef, &metadata.ExpiresAt, &consumedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return lease, access.AccessProfileMetadata{}, false, nil
	}
	if err != nil {
		return lease, access.AccessProfileMetadata{}, false, mapError(err)
	}
	return lease, metadata, consumedAt == nil && metadata.ExpiresAt.After(time.Now().UTC()), nil
}

func validateAccessLeaseProfileRequest(request access.AccessLeaseProfileRequest) error {
	if request.Lease.ID() == "" || request.Lease.State() != access.AccessConfiguring ||
		request.Job.LeaseID != request.Lease.ID() || request.Job.SandboxID != request.Lease.SandboxID() || request.Job.Generation != request.Lease.SandboxGeneration() ||
		len(request.Profile.TokenHash) != 64 || request.Profile.SecretRef == "" || request.Profile.ExpiresAt.IsZero() || request.Profile.ExpiresAt.After(request.Lease.ExpiresAt()) {
		return sandbox.ErrConflict
	}
	return nil
}

var _ access.AccessLeaseProfileRequestStore = (*Store)(nil)
