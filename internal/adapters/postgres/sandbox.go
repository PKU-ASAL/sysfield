package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type operationJSON struct {
	ExternalID string                  `json:"external_id"`
	Status     sandbox.OperationStatus `json:"status"`
	Handle     json.RawMessage         `json:"handle,omitempty"`
	Error      string                  `json:"error,omitempty"`
}

func (s *Store) CreateSandboxes(ctx context.Context, sandboxes []sandbox.Sandbox) error {
	return s.createSandboxes(ctx, sandboxes, false)
}

func (s *Store) PrepareSandboxes(ctx context.Context, sandboxes []sandbox.Sandbox) error {
	return s.createSandboxes(ctx, sandboxes, true)
}

func (s *Store) createSandboxes(ctx context.Context, sandboxes []sandbox.Sandbox, createJobIntents bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin create sandboxes: %w", err)
	}
	defer tx.Rollback(ctx)
	if createJobIntents {
		existing := 0
		for _, box := range sandboxes {
			retry, err := preparedSandboxExists(ctx, tx, box)
			if err != nil {
				return err
			}
			if retry {
				existing++
			}
		}
		if existing == len(sandboxes) {
			return nil
		}
		if existing > 0 {
			return sandbox.ErrAlreadyExists
		}
	}
	for _, box := range sandboxes {
		revision, err := scanRevision(tx.QueryRow(ctx, `
			SELECT id, scenario_id, provider, source, digest, content, created_at, bundle_digest, bundle_ref, bundle_size, manifest_version
			FROM scenario_revisions WHERE id=$1`, box.RevisionID()))
		if err != nil {
			return fmt.Errorf("load sandbox revision %q: %w", box.RevisionID(), err)
		}
		if err := sandbox.ValidateSandboxRevision(box, revision); err != nil {
			return err
		}
		if err := insertSandbox(ctx, tx, box); err != nil {
			return fmt.Errorf("create sandbox %q: %w", box.ID(), mapError(err))
		}
		if createJobIntents {
			if _, err := s.allocateNetworkLease(ctx, tx, box); err != nil {
				return fmt.Errorf("allocate network for sandbox %q: %w", box.ID(), err)
			}
		}
		payload, err := json.Marshal(map[string]any{"revision_id": box.RevisionID(), "generation": box.Generation()})
		if err != nil {
			return fmt.Errorf("marshal sandbox event: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id, event_type, aggregate_id, aggregate_type, occurred_at, payload) VALUES ($1,$2,$3,$4,$5,$6)`, randomID(), sandbox.EventSandboxProvisionRequested, box.ID(), "sandbox", box.CreatedAt().UTC(), payload); err != nil {
			return fmt.Errorf("create sandbox event: %w", mapError(err))
		}
		if createJobIntents {
			jobPayload, err := json.Marshal(sandbox.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()})
			if err != nil {
				return fmt.Errorf("marshal provision job: %w", err)
			}
			jobKey := fmt.Sprintf("provision:%s:%d", box.ID(), box.Generation())
			if _, err := tx.Exec(ctx, `INSERT INTO job_intents (job_key, job_type, payload, created_at) VALUES ($1,$2,$3,$4)`, jobKey, "provision_sandbox", jobPayload, box.CreatedAt().UTC()); err != nil {
				return fmt.Errorf("create provision job intent: %w", mapError(err))
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit create sandboxes: %w", mapError(err))
	}
	return nil
}

func preparedSandboxExists(ctx context.Context, tx pgx.Tx, box sandbox.Sandbox) (bool, error) {
	var revisionID, provider string
	var generation int64
	err := tx.QueryRow(ctx, `SELECT revision_id,provider,generation FROM sandboxes WHERE id=$1`, box.ID()).Scan(&revisionID, &provider, &generation)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check prepared sandbox %q: %w", box.ID(), err)
	}
	if revisionID != box.RevisionID() || provider != box.Provider() || generation != box.Generation() {
		return false, sandbox.ErrAlreadyExists
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM network_leases WHERE sandbox_id=$1 AND generation=$2)`, box.ID(), box.Generation()).Scan(&exists); err != nil {
		return false, fmt.Errorf("check network lease for sandbox %q: %w", box.ID(), err)
	}
	if !exists {
		return false, fmt.Errorf("sandbox %q exists without network lease: %w", box.ID(), sandbox.ErrConflict)
	}
	return true, nil
}

func insertSandbox(ctx context.Context, tx pgx.Tx, box sandbox.Sandbox) error {
	snapshot := box.Snapshot()
	handle, operation, err := encodeProviderData(snapshot)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO sandboxes
		(id, revision_id, provider, generation, state, provider_handle, provider_operation, provider_instance_key, quarantine_reason, version, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),$9,$10,$11,$12)`,
		snapshot.ID, snapshot.RevisionID, snapshot.Provider, snapshot.Generation, snapshot.State,
		handle, operation, snapshot.ProviderInstanceKey, snapshot.QuarantineReason, snapshot.Version, snapshot.CreatedAt.UTC(), snapshot.UpdatedAt.UTC())
	if err != nil {
		return err
	}
	return upsertProviderOperation(ctx, tx, snapshot, operation)
}

func (s *Store) GetSandbox(ctx context.Context, id string) (sandbox.Sandbox, error) {
	return scanSandbox(s.pool.QueryRow(ctx, sandboxSelect+` WHERE id = $1`, id))
}

func (s *Store) ListSandboxes(ctx context.Context) ([]sandbox.Sandbox, error) {
	rows, err := s.pool.Query(ctx, sandboxSelect+` ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	defer rows.Close()
	result := make([]sandbox.Sandbox, 0)
	for rows.Next() {
		box, err := scanSandbox(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, box)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list sandboxes: %w", err)
	}
	return result, nil
}

func (s *Store) UpdateSandbox(ctx context.Context, box sandbox.Sandbox, expectedVersion int64) error {
	return s.updateSandbox(ctx, box, expectedVersion, "", nil, nil)
}

func (s *Store) UpdateSandboxWithEvent(ctx context.Context, box sandbox.Sandbox, expectedVersion int64, eventType sandbox.EventType, payload []byte) error {
	if eventType == "" {
		return fmt.Errorf("event type is required")
	}
	return s.updateSandbox(ctx, box, expectedVersion, eventType, payload, nil)
}

func (s *Store) UpdateSandboxWithEventAndJobIntent(ctx context.Context, box sandbox.Sandbox, expectedVersion int64, eventType sandbox.EventType, payload []byte, intent sandbox.JobIntent) error {
	if eventType == "" || intent.Key == "" || intent.Type == "" || !json.Valid(intent.Payload) {
		return fmt.Errorf("event and job intent are required")
	}
	return s.updateSandbox(ctx, box, expectedVersion, eventType, payload, &intent)
}

// RequestDestroy performs the lifecycle transition and durable destroy intent.
// The optimistic version check makes concurrent requests safe and idempotent.
func (s *Store) RequestDestroy(ctx context.Context, id string, retry bool) (sandbox.Sandbox, error) {
	var result sandbox.Sandbox
	err := s.WithProviderMutationLock(ctx, id, func(lockCtx context.Context) error {
		var requestErr error
		result, requestErr = s.requestDestroy(lockCtx, id, retry)
		return requestErr
	})
	return result, err
}

func (s *Store) requestDestroy(ctx context.Context, id string, retry bool) (sandbox.Sandbox, error) {
	box, err := s.GetSandbox(ctx, id)
	if err != nil {
		return sandbox.Sandbox{}, err
	}
	if !retry && box.State() == sandbox.SandboxPending && !box.ProviderCleanupRequired() {
		return s.cancelPendingSandbox(ctx, box, time.Now().UTC(), s.networkConfig.Cooldown)
	}
	leaseGeneration := box.Generation()
	if retry {
		if err := s.pool.QueryRow(ctx, `SELECT generation FROM network_leases WHERE sandbox_id=$1 AND state='active'`, box.ID()).Scan(&leaseGeneration); err != nil {
			return box, mapError(err)
		}
		if _, err = box.RetryDestroy(); err != nil {
			return box, err
		}
	} else {
		if box.State() == sandbox.SandboxDestroying || box.State() == sandbox.SandboxDestroyed || box.State() == sandbox.SandboxDestroyFailed {
			return box, nil
		}
		if _, err = box.BeginDestroy(); err != nil {
			return box, err
		}
	}
	payload, err := json.Marshal(map[string]any{"generation": box.Generation(), "retry": retry})
	if err != nil {
		return sandbox.Sandbox{}, err
	}
	jobPayload, err := json.Marshal(sandbox.DestroyJob{SandboxID: box.ID(), Generation: box.Generation(), LeaseGeneration: leaseGeneration})
	if err != nil {
		return sandbox.Sandbox{}, err
	}
	intent := sandbox.JobIntent{Key: fmt.Sprintf("destroy:%s:%d", box.ID(), box.Generation()), Type: "destroy_sandbox", Payload: jobPayload}
	if err := s.UpdateSandboxWithEventAndJobIntent(ctx, box, box.Version()-1, sandbox.EventSandboxDestroyRequested, payload, intent); err != nil {
		return sandbox.Sandbox{}, err
	}
	return box, nil
}

func (s *Store) cancelPendingSandbox(ctx context.Context, box sandbox.Sandbox, cancelledAt time.Time, cooldown time.Duration) (sandbox.Sandbox, error) {
	originalGeneration := box.Generation()
	expectedVersion := box.Version()
	if _, err := box.CancelPending(); err != nil {
		return sandbox.Sandbox{}, err
	}
	snapshot := box.Snapshot()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("begin cancel pending sandbox: %w", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE sandboxes SET generation=$1,state=$2,version=$3,updated_at=$4
		WHERE id=$5 AND version=$6 AND state='pending' AND provider_handle IS NULL AND provider_operation IS NULL AND provider_instance_key IS NULL`,
		snapshot.Generation, snapshot.State, snapshot.Version, snapshot.UpdatedAt.UTC(), snapshot.ID, expectedVersion)
	if err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("cancel pending sandbox: %w", mapError(err))
	}
	if tag.RowsAffected() != 1 {
		return sandbox.Sandbox{}, sandbox.ErrConflict
	}
	tag, err = tx.Exec(ctx, `UPDATE network_leases SET state='cooling',released_at=$3::timestamptz,reusable_at=$3::timestamptz+$4::interval
		WHERE sandbox_id=$1 AND generation=$2 AND state='active'`, box.ID(), originalGeneration, cancelledAt, cooldown.String())
	if err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("release cancelled sandbox network: %w", mapError(err))
	}
	if tag.RowsAffected() != 1 {
		return sandbox.Sandbox{}, fmt.Errorf("cancelled sandbox network lease is not active: %w", sandbox.ErrConflict)
	}
	_, err = tx.Exec(ctx, `UPDATE job_intents SET failed_at=$4,error='sandbox cancelled before provider provisioning',claimed_until=NULL,claim_token=NULL
		WHERE dispatched_at IS NULL AND failed_at IS NULL AND job_key IN ($1,$2,$3)`,
		fmt.Sprintf("provision:%s:%d", box.ID(), originalGeneration),
		fmt.Sprintf("initialize:%s:%d", box.ID(), originalGeneration),
		fmt.Sprintf("verify:%s:%d", box.ID(), originalGeneration),
		cancelledAt)
	if err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("close cancelled sandbox intents: %w", mapError(err))
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "cancelled_before_provision": true})
	if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id,event_type,aggregate_id,aggregate_type,occurred_at,payload) VALUES($1,$2,$3,$4,$5,$6)`,
		randomID(), sandbox.EventSandboxDestroyed, box.ID(), "sandbox", cancelledAt, payload); err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("record pending sandbox cancellation: %w", mapError(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("commit pending sandbox cancellation: %w", mapError(err))
	}
	return box, nil
}

func (s *Store) updateSandbox(ctx context.Context, box sandbox.Sandbox, expectedVersion int64, eventType sandbox.EventType, payload []byte, intent *sandbox.JobIntent) error {
	snapshot := box.Snapshot()
	if snapshot.Version != expectedVersion+1 {
		return sandbox.ErrConflict
	}
	handle, operation, err := encodeProviderData(snapshot)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin update sandbox: %w", err)
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE sandboxes SET generation=$1, state=$2, provider_handle=$3, provider_operation=$4,
		provider_instance_key=NULLIF($5,''), quarantine_reason=$6, version=$7, updated_at=$8
		WHERE id=$9 AND version=$10`, snapshot.Generation, snapshot.State, handle, operation, snapshot.ProviderInstanceKey,
		snapshot.QuarantineReason, snapshot.Version, snapshot.UpdatedAt.UTC(), snapshot.ID, expectedVersion)
	if err != nil {
		return fmt.Errorf("update sandbox: %w", mapError(err))
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	if err := upsertProviderOperation(ctx, tx, snapshot, operation); err != nil {
		return fmt.Errorf("update provider operation: %w", mapError(err))
	}
	if eventType != "" {
		if len(payload) == 0 || !json.Valid(payload) {
			return fmt.Errorf("event payload must be valid JSON")
		}
		if _, err := tx.Exec(ctx, `INSERT INTO domain_events (id, event_type, aggregate_id, aggregate_type, occurred_at, payload)
			VALUES ($1,$2,$3,$4,$5,$6)`, randomID(), eventType, snapshot.ID, "sandbox", snapshot.UpdatedAt.UTC(), payload); err != nil {
			return fmt.Errorf("insert sandbox event: %w", mapError(err))
		}
	}
	if intent != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO job_intents (job_key, job_type, payload, created_at) VALUES ($1,$2,$3,$4)
			ON CONFLICT (job_key) DO UPDATE SET job_type=EXCLUDED.job_type, payload=EXCLUDED.payload,
			created_at=EXCLUDED.created_at, claimed_until=NULL, claim_token=NULL, dispatched_at=NULL, failed_at=NULL, error=NULL`, intent.Key, intent.Type, intent.Payload, snapshot.UpdatedAt.UTC()); err != nil {
			return fmt.Errorf("insert job intent: %w", mapError(err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit update sandbox: %w", mapError(err))
	}
	return nil
}

const sandboxSelect = `SELECT id, revision_id, provider, generation, state, provider_handle, provider_operation,
	COALESCE(provider_instance_key, ''), quarantine_reason, version, created_at, updated_at FROM sandboxes`

type rowScanner interface{ Scan(...any) error }

func scanSandbox(row rowScanner) (sandbox.Sandbox, error) {
	var snapshot sandbox.SandboxSnapshot
	var handleRaw, operationRaw []byte
	if err := row.Scan(&snapshot.ID, &snapshot.RevisionID, &snapshot.Provider, &snapshot.Generation,
		&snapshot.State, &handleRaw, &operationRaw, &snapshot.ProviderInstanceKey, &snapshot.QuarantineReason, &snapshot.Version,
		&snapshot.CreatedAt, &snapshot.UpdatedAt); err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("scan sandbox: %w", mapError(err))
	}
	snapshot.CreatedAt = snapshot.CreatedAt.UTC()
	snapshot.UpdatedAt = snapshot.UpdatedAt.UTC()
	if len(handleRaw) > 0 {
		handle, err := sandbox.NewProviderHandle(append(json.RawMessage(nil), handleRaw...))
		if err != nil {
			return sandbox.Sandbox{}, fmt.Errorf("decode provider handle: %w", err)
		}
		snapshot.ProviderHandle = handle
	}
	if len(operationRaw) > 0 {
		var stored operationJSON
		if err := json.Unmarshal(operationRaw, &stored); err != nil {
			return sandbox.Sandbox{}, fmt.Errorf("decode provider operation: %w", err)
		}
		var handle sandbox.ProviderHandle
		if len(stored.Handle) > 0 {
			var err error
			handle, err = sandbox.NewProviderHandle(append(json.RawMessage(nil), stored.Handle...))
			if err != nil {
				return sandbox.Sandbox{}, fmt.Errorf("decode operation handle: %w", err)
			}
		}
		snapshot.ProviderOperation = sandbox.ProviderOperation{ExternalID: stored.ExternalID, InstanceKey: snapshot.ProviderInstanceKey, Status: stored.Status, Handle: handle, Error: stored.Error}
	}
	box, err := sandbox.RehydrateSandbox(snapshot)
	if err != nil {
		return sandbox.Sandbox{}, fmt.Errorf("rehydrate sandbox: %w", err)
	}
	return box, nil
}

func encodeProviderData(snapshot sandbox.SandboxSnapshot) ([]byte, []byte, error) {
	var handle []byte
	if snapshot.ProviderHandle.Valid() {
		handle = append([]byte(nil), snapshot.ProviderHandle.RawMessage()...)
	}
	var operation []byte
	if snapshot.ProviderOperation.ExternalID != "" {
		encoded, err := json.Marshal(operationJSON{ExternalID: snapshot.ProviderOperation.ExternalID, Status: snapshot.ProviderOperation.Status, Handle: snapshot.ProviderOperation.Handle.RawMessage(), Error: snapshot.ProviderOperation.Error})
		if err != nil {
			return nil, nil, fmt.Errorf("encode provider operation: %w", err)
		}
		operation = encoded
	}
	return handle, operation, nil
}

func upsertProviderOperation(ctx context.Context, tx pgx.Tx, snapshot sandbox.SandboxSnapshot, payload []byte) error {
	operation := snapshot.ProviderOperation
	if operation.ExternalID == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO provider_operations (sandbox_id, provider, external_id, status, payload, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (sandbox_id, external_id) DO UPDATE SET status=EXCLUDED.status, payload=EXCLUDED.payload, updated_at=EXCLUDED.updated_at`,
		snapshot.ID, snapshot.Provider, operation.ExternalID, operation.Status, payload, snapshot.UpdatedAt.UTC())
	return err
}

func randomID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("crypto/rand unavailable: " + err.Error())
	}
	return hex.EncodeToString(raw[:])
}
