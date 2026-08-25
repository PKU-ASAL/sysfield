package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) CreateConnectionAccess(ctx context.Context, request access.ConnectionAccessRequest) error {
	if err := validateConnectionAccessRequest(request); err != nil {
		return err
	}
	if request.Operation.Type != access.ConnectionOperationCreate || !operationMatchesRequest(request) {
		return sandbox.ErrConflict
	}
	return s.competitionMutation(ctx, request.Connection.ID, func(tx pgx.Tx) error {
		if err := insertPreparedAccess(ctx, tx, request); err != nil {
			return err
		}
		c := request.Connection
		if _, err := tx.Exec(ctx, `INSERT INTO connections(id,assignment_id,sandbox_id,current_lease_id,pending_lease_id,state,expires_at,version,created_at,updated_at) VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10)`, c.ID, c.AssignmentID, c.SandboxID, c.CurrentLeaseID, c.PendingLeaseID, c.State, c.ExpiresAt, c.Version, c.CreatedAt, c.UpdatedAt); err != nil {
			return mapError(err)
		}
		return insertConnectionOperation(ctx, tx, request.Operation, request.Profile.TokenHash)
	})
}

func (s *Store) UpdateConnectionAccess(ctx context.Context, request access.ConnectionAccessRequest, expected int64, revokeLeaseID string) error {
	if err := validateConnectionAccessRequest(request); err != nil {
		return err
	}
	if request.Operation.Type != "" && ((request.Operation.Type != access.ConnectionOperationRotate && request.Operation.Type != access.ConnectionOperationRetry) || !operationMatchesRequest(request)) {
		return sandbox.ErrConflict
	}
	return s.competitionMutation(ctx, request.Connection.ID, func(tx pgx.Tx) error {
		if err := insertPreparedAccess(ctx, tx, request); err != nil {
			return err
		}
		c := request.Connection
		tag, err := tx.Exec(ctx, `UPDATE connections SET current_lease_id=NULLIF($1,''),pending_lease_id=NULLIF($2,''),state=$3,expires_at=$4,version=$5,updated_at=$6 WHERE id=$7 AND version=$8`, c.CurrentLeaseID, c.PendingLeaseID, c.State, c.ExpiresAt, c.Version, c.UpdatedAt, c.ID, expected)
		if err != nil {
			return mapError(err)
		}
		if tag.RowsAffected() == 0 {
			return sandbox.ErrConflict
		}
		if revokeLeaseID != "" {
			if _, err := requestAccessLeaseRevokeTx(ctx, tx, revokeLeaseID); err != nil {
				return err
			}
		}
		if request.Operation.Type != "" {
			return insertConnectionOperation(ctx, tx, request.Operation, request.Profile.TokenHash)
		}
		return nil
	})
}

func operationMatchesRequest(request access.ConnectionAccessRequest) bool {
	return request.Operation.AssignmentID == request.Connection.AssignmentID &&
		request.Operation.ConnectionID == request.Connection.ID &&
		request.Operation.LeaseID == request.Lease.ID()
}

func insertPreparedAccess(ctx context.Context, tx pgx.Tx, request access.ConnectionAccessRequest) error {
	v := request.Lease.Snapshot()
	if _, err := tx.Exec(ctx, `INSERT INTO access_leases (id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,revoked_at,helper_operation,version,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6::inet,$7::cidr,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.SandboxID, v.SandboxGeneration, v.ClientPublicKey, v.KeyFingerprint, v.ClientAddress.String(), v.SandboxCIDR.String(), v.State, v.ExpiresAt, v.RevokedAt, v.HelperOperation, v.Version, v.CreatedAt, v.UpdatedAt); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES($1,$2,'',$3,$4,now())`, request.Profile.TokenHash, v.ID, request.Profile.SecretRef, request.Profile.ExpiresAt); err != nil {
		return mapError(err)
	}
	intent := request.Job.Intent()
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,$2,$3,now())`, intent.Key, intent.Type, intent.Payload); err != nil {
		return mapError(err)
	}
	return nil
}

func insertConnectionOperation(ctx context.Context, tx pgx.Tx, operation access.ConnectionOperation, profileTokenHash string) error {
	if operation.Type != access.ConnectionOperationCreate && operation.Type != access.ConnectionOperationRotate && operation.Type != access.ConnectionOperationRetry {
		return sandbox.ErrConflict
	}
	if operation.AssignmentID == "" || operation.ConnectionID == "" || operation.LeaseID == "" || len(operation.IdempotencyKeyHash) != 64 || len(profileTokenHash) != 64 {
		return sandbox.ErrConflict
	}
	_, err := tx.Exec(ctx, `INSERT INTO connection_operations(operation,assignment_id,connection_id,lease_id,profile_token_hash,idempotency_key_hash) VALUES($1,$2,$3,$4,$5,$6)`, operation.Type, operation.AssignmentID, operation.ConnectionID, operation.LeaseID, profileTokenHash, operation.IdempotencyKeyHash)
	return mapError(err)
}

func validateConnectionAccessRequest(request access.ConnectionAccessRequest) error {
	if _, err := access.RehydrateConnection(request.Connection); err != nil {
		return err
	}
	if request.Lease.ID() == "" || request.Lease.State() != access.AccessConfiguring || request.Connection.PendingLeaseID != request.Lease.ID() {
		return sandbox.ErrConflict
	}
	if request.Job.LeaseID != request.Lease.ID() || request.Job.SandboxID != request.Lease.SandboxID() || request.Job.Generation != request.Lease.SandboxGeneration() {
		return sandbox.ErrConflict
	}
	if len(request.Profile.TokenHash) != 64 || request.Profile.SecretRef == "" || request.Profile.ExpiresAt.IsZero() {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) GetConnectionAccessOperation(ctx context.Context, operation access.ConnectionOperationType, scope, keyHash string, now time.Time) (access.ConnectionAccessResult, error) {
	if (operation != access.ConnectionOperationCreate && operation != access.ConnectionOperationRotate && operation != access.ConnectionOperationRetry) || scope == "" || len(keyHash) != 64 {
		return access.ConnectionAccessResult{}, sandbox.ErrConflict
	}
	query := `SELECT connection_id,lease_id,profile_token_hash FROM connection_operations WHERE operation=$1 AND idempotency_key_hash=$2 AND connection_id=$3`
	if operation == access.ConnectionOperationCreate {
		query = `SELECT connection_id,lease_id,profile_token_hash FROM connection_operations WHERE operation=$1 AND idempotency_key_hash=$2 AND assignment_id=$3`
	}
	var connectionID, leaseID, profileTokenHash string
	if err := s.pool.QueryRow(ctx, query, operation, keyHash, scope).Scan(&connectionID, &leaseID, &profileTokenHash); err != nil {
		return access.ConnectionAccessResult{}, mapError(err)
	}
	connection, err := s.GetConnection(ctx, connectionID)
	if err != nil {
		return access.ConnectionAccessResult{}, err
	}
	if !connection.CanRecoverAccessProfile(leaseID) {
		return access.ConnectionAccessResult{}, sandbox.ErrConflict
	}
	lease, err := s.GetAccessLease(ctx, leaseID)
	if err != nil {
		return access.ConnectionAccessResult{}, err
	}
	result := access.ConnectionAccessResult{Connection: connection, Lease: lease}
	err = s.pool.QueryRow(ctx, `SELECT secret_ref FROM access_profiles WHERE token_hash=$1 AND lease_id=$2 AND consumed_at IS NULL AND expires_at>$3 AND secret_ref IS NOT NULL`, profileTokenHash, leaseID, now).Scan(&result.SecretRef)
	if err == nil {
		result.ProfileAvailable = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return access.ConnectionAccessResult{}, mapError(err)
	}
	return result, nil
}

var _ access.ConnectionAccessStore = (*Store)(nil)
