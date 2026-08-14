package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/core"
)

func (s *Store) CompleteInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, verifiedKeys []string, eventType core.EventType, payload []byte) error {
	if (initialization.Version != expectedInitialization && initialization.Version != expectedInitialization+1) || box.Version() != expectedSandbox+1 || eventType == "" || !json.Valid(payload) {
		return core.ErrConflict
	}
	snapshot := box.Snapshot()
	handle, operation, err := encodeProviderData(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin complete initialization: %w", err)
	}
	defer tx.Rollback(ctx)
	initTag, err := tx.Exec(ctx, `UPDATE initializations SET state=$1,version=$2,attempt=$3,last_error_class=$4,updated_at=$5 WHERE id=$6 AND sandbox_id=$7 AND generation=$8 AND revision_id=$9 AND bundle_digest=$10 AND version=$11`, initialization.State, initialization.Version, initialization.Attempt, initialization.LastErrorClass, initialization.UpdatedAt.UTC(), initialization.ID, initialization.SandboxID, initialization.Generation, initialization.RevisionID, initialization.BundleDigest, expectedInitialization)
	if err != nil {
		return mapError(err)
	}
	if initTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	boxTag, err := tx.Exec(ctx, `UPDATE sandboxes SET state=$1, provider_handle=$2, provider_operation=$3, provider_instance_key=NULLIF($4,''), quarantine_reason=$5, version=$6, updated_at=$7 WHERE id=$8 AND version=$9`, snapshot.State, handle, operation, snapshot.ProviderInstanceKey, snapshot.QuarantineReason, snapshot.Version, snapshot.UpdatedAt.UTC(), snapshot.ID, expectedSandbox)
	if err != nil {
		return mapError(err)
	}
	if boxTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	valueTag, err := tx.Exec(ctx, `UPDATE generated_value_instances SET state='verified' WHERE sandbox_id=$1 AND generation=$2 AND definition_key=ANY($3::text[]) AND state='active'`, initialization.SandboxID, initialization.Generation, verifiedKeys)
	if err != nil {
		return mapError(err)
	}
	if valueTag.RowsAffected() != int64(len(verifiedKeys)) {
		return core.ErrConflict
	}
	if err := upsertProviderOperation(ctx, tx, snapshot, operation); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id,event_type,aggregate_id,aggregate_type,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6)`, randomID(), eventType, snapshot.ID, "sandbox", snapshot.UpdatedAt.UTC(), payload); err != nil {
		return mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapError(err)
	}
	return nil
}

func (s *Store) FailInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, eventType core.EventType, payload []byte) error {
	if initialization.Version != expectedInitialization+1 || box.Version() != expectedSandbox+1 || initialization.State != core.InitializationFailed || box.State() != core.SandboxQuarantined || eventType == "" || !json.Valid(payload) {
		return core.ErrConflict
	}
	snapshot := box.Snapshot()
	handle, operation, err := encodeProviderData(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin fail initialization: %w", err)
	}
	defer tx.Rollback(ctx)
	initTag, err := tx.Exec(ctx, `UPDATE initializations SET state=$1,version=$2,attempt=$3,last_error_class=$4,updated_at=$5 WHERE id=$6 AND sandbox_id=$7 AND generation=$8 AND revision_id=$9 AND bundle_digest=$10 AND version=$11`, initialization.State, initialization.Version, initialization.Attempt, initialization.LastErrorClass, initialization.UpdatedAt.UTC(), initialization.ID, initialization.SandboxID, initialization.Generation, initialization.RevisionID, initialization.BundleDigest, expectedInitialization)
	if err != nil {
		return mapError(err)
	}
	if initTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	boxTag, err := tx.Exec(ctx, `UPDATE sandboxes SET state=$1, provider_handle=$2, provider_operation=$3, provider_instance_key=NULLIF($4,''), quarantine_reason=$5, version=$6, updated_at=$7 WHERE id=$8 AND version=$9`, snapshot.State, handle, operation, snapshot.ProviderInstanceKey, snapshot.QuarantineReason, snapshot.Version, snapshot.UpdatedAt.UTC(), snapshot.ID, expectedSandbox)
	if err != nil {
		return mapError(err)
	}
	if boxTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	if err := upsertProviderOperation(ctx, tx, snapshot, operation); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id,event_type,aggregate_id,aggregate_type,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6)`, randomID(), eventType, snapshot.ID, "sandbox", snapshot.UpdatedAt.UTC(), payload); err != nil {
		return mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapError(err)
	}
	return nil
}

func (s *Store) HandoffInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, eventType core.EventType, payload []byte, intent core.JobIntent) error {
	if initialization.Version != expectedInitialization+1 || initialization.State != core.InitializationVerifying || box.Version() != expectedSandbox+1 || box.State() != core.SandboxVerifying || eventType == "" || !json.Valid(payload) || intent.Key == "" || intent.Type == "" || !json.Valid(intent.Payload) {
		return core.ErrConflict
	}
	snapshot := box.Snapshot()
	handle, operation, err := encodeProviderData(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin initialization handoff: %w", err)
	}
	defer tx.Rollback(ctx)
	initTag, err := tx.Exec(ctx, `UPDATE initializations SET state=$1,version=$2,attempt=$3,last_error_class=$4,updated_at=$5 WHERE id=$6 AND sandbox_id=$7 AND generation=$8 AND revision_id=$9 AND bundle_digest=$10 AND version=$11`, initialization.State, initialization.Version, initialization.Attempt, initialization.LastErrorClass, initialization.UpdatedAt.UTC(), initialization.ID, initialization.SandboxID, initialization.Generation, initialization.RevisionID, initialization.BundleDigest, expectedInitialization)
	if err != nil {
		return mapError(err)
	}
	if initTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	boxTag, err := tx.Exec(ctx, `UPDATE sandboxes SET state=$1, provider_handle=$2, provider_operation=$3, provider_instance_key=NULLIF($4,''), quarantine_reason=$5, version=$6, updated_at=$7 WHERE id=$8 AND version=$9`, snapshot.State, handle, operation, snapshot.ProviderInstanceKey, snapshot.QuarantineReason, snapshot.Version, snapshot.UpdatedAt.UTC(), snapshot.ID, expectedSandbox)
	if err != nil {
		return mapError(err)
	}
	if boxTag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	if err := upsertProviderOperation(ctx, tx, snapshot, operation); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id,event_type,aggregate_id,aggregate_type,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6)`, randomID(), eventType, snapshot.ID, "sandbox", snapshot.UpdatedAt.UTC(), payload); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents (job_key,job_type,payload,created_at) VALUES($1,$2,$3,$4) ON CONFLICT(job_key) DO UPDATE SET job_type=EXCLUDED.job_type,payload=EXCLUDED.payload,created_at=EXCLUDED.created_at,claimed_until=NULL,claim_token=NULL,dispatched_at=NULL,failed_at=NULL,error=NULL`, intent.Key, intent.Type, intent.Payload, snapshot.UpdatedAt.UTC()); err != nil {
		return mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return mapError(err)
	}
	return nil
}

func (s *Store) EnsureGeneratedValue(ctx context.Context, candidate core.GeneratedValueInstance) (core.GeneratedValueInstance, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return core.GeneratedValueInstance{}, false, err
	}
	defer tx.Rollback(ctx)
	var winner core.GeneratedValueInstance
	err = tx.QueryRow(ctx, `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(sandbox_id,generation,definition_key) DO NOTHING RETURNING id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at,COALESCE(retired_at,'0001-01-01'::timestamptz)`, candidate.ID, candidate.SandboxID, candidate.Generation, candidate.DefinitionKey, candidate.Purpose, candidate.SecretRef, candidate.Digest, candidate.DefinitionDigest, candidate.State, candidate.CreatedAt.UTC()).Scan(&winner.ID, &winner.SandboxID, &winner.Generation, &winner.DefinitionKey, &winner.Purpose, &winner.SecretRef, &winner.Digest, &winner.DefinitionDigest, &winner.State, &winner.CreatedAt, &winner.RetiredAt)
	created := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return winner, false, mapError(err)
	}
	if !created {
		var definitionDigest *string
		err = tx.QueryRow(ctx, `SELECT id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at,COALESCE(retired_at,'0001-01-01'::timestamptz) FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND definition_key=$3 FOR UPDATE`, candidate.SandboxID, candidate.Generation, candidate.DefinitionKey).Scan(&winner.ID, &winner.SandboxID, &winner.Generation, &winner.DefinitionKey, &winner.Purpose, &winner.SecretRef, &winner.Digest, &definitionDigest, &winner.State, &winner.CreatedAt, &winner.RetiredAt)
		if err != nil {
			return winner, false, mapError(err)
		}
		if winner.Purpose != candidate.Purpose || winner.State != core.GeneratedValueActive {
			return winner, false, core.ErrConflict
		}
		if definitionDigest == nil {
			tag, err := tx.Exec(ctx, `UPDATE generated_value_instances SET definition_digest=$1 WHERE id=$2 AND definition_digest IS NULL`, candidate.DefinitionDigest, winner.ID)
			if err != nil {
				return winner, false, mapError(err)
			}
			if tag.RowsAffected() != 1 {
				return winner, false, core.ErrConflict
			}
			winner.DefinitionDigest = candidate.DefinitionDigest
		} else {
			winner.DefinitionDigest = *definitionDigest
			if winner.DefinitionDigest != candidate.DefinitionDigest {
				return winner, false, core.ErrConflict
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		if created {
			return winner, false, &core.GeneratedValuePersistenceError{Err: err, CandidateMayBeCommitted: true}
		}
		return winner, false, err
	}
	return winner, created, nil
}
func (s *Store) GetGeneratedValue(ctx context.Context, sandbox string, generation int64, key string) (core.GeneratedValueInstance, error) {
	var v core.GeneratedValueInstance
	err := s.pool.QueryRow(ctx, `SELECT id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,state,created_at,COALESCE(retired_at,'0001-01-01'::timestamptz) FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND definition_key=$3`, sandbox, generation, key).Scan(&v.ID, &v.SandboxID, &v.Generation, &v.DefinitionKey, &v.Purpose, &v.SecretRef, &v.Digest, &v.State, &v.CreatedAt, &v.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, core.ErrNotFound
	}
	return v, err
}

func (s *Store) ListGeneratedValueMetadata(ctx context.Context, sandbox string, generation int64) ([]core.GeneratedValueMetadata, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,sandbox_id,generation,definition_key,purpose,digest,COALESCE(definition_digest,''),state,created_at,COALESCE(retired_at,'0001-01-01'::timestamptz) FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 ORDER BY definition_key,id`, sandbox, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]core.GeneratedValueMetadata, 0)
	for rows.Next() {
		var value core.GeneratedValueMetadata
		if err := rows.Scan(&value.ID, &value.SandboxID, &value.Generation, &value.DefinitionKey, &value.Purpose, &value.Digest, &value.DefinitionDigest, &value.State, &value.CreatedAt, &value.RetiredAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (s *Store) SaveInitialization(ctx context.Context, v core.Initialization) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO initializations(id,sandbox_id,generation,revision_id,bundle_digest,state,version,attempt,last_error_class,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, v.ID, v.SandboxID, v.Generation, v.RevisionID, v.BundleDigest, v.State, v.Version, v.Attempt, v.LastErrorClass, v.CreatedAt.UTC(), v.UpdatedAt.UTC())
	return mapError(err)
}
func (s *Store) GetInitialization(ctx context.Context, sandbox string, generation int64) (core.Initialization, error) {
	var v core.Initialization
	err := s.pool.QueryRow(ctx, `SELECT id,sandbox_id,generation,revision_id,bundle_digest,state,version,attempt,last_error_class,created_at,updated_at FROM initializations WHERE sandbox_id=$1 AND generation=$2`, sandbox, generation).Scan(&v.ID, &v.SandboxID, &v.Generation, &v.RevisionID, &v.BundleDigest, &v.State, &v.Version, &v.Attempt, &v.LastErrorClass, &v.CreatedAt, &v.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, core.ErrNotFound
	}
	return v, err
}
func (s *Store) UpdateInitialization(ctx context.Context, v core.Initialization, expected int64) error {
	if v.Version != expected+1 {
		return core.ErrConflict
	}
	tag, err := s.pool.Exec(ctx, `UPDATE initializations SET state=$1,version=$2,attempt=$3,last_error_class=$4,updated_at=$5 WHERE id=$6 AND sandbox_id=$7 AND generation=$8 AND revision_id=$9 AND bundle_digest=$10 AND version=$11`, v.State, v.Version, v.Attempt, v.LastErrorClass, v.UpdatedAt.UTC(), v.ID, v.SandboxID, v.Generation, v.RevisionID, v.BundleDigest, expected)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return core.ErrConflict
	}
	return nil
}
func (s *Store) RetireGeneratedValue(ctx context.Context, id string) (core.GeneratedValueInstance, error) {
	var v core.GeneratedValueInstance
	err := s.pool.QueryRow(ctx, `UPDATE generated_value_instances SET state='retired',retired_at=COALESCE(retired_at,now()) WHERE id=$1 RETURNING id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,state,created_at,retired_at`, id).Scan(&v.ID, &v.SandboxID, &v.Generation, &v.DefinitionKey, &v.Purpose, &v.SecretRef, &v.Digest, &v.State, &v.CreatedAt, &v.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, core.ErrNotFound
	}
	if err != nil {
		return v, fmt.Errorf("retire generated value: %w", err)
	}
	return v, nil
}
