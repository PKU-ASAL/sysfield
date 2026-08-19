package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/sandbox"
)

const preparationAbortAction = "competition.preparation.abort"

func (s *Store) BeginPreparationAbort(ctx context.Context, command competition.AbortPreparationCommand) (competition.AbortPreparationResult, error) {
	var result competition.AbortPreparationResult
	if err := command.Validate(); err != nil {
		return result, err
	}
	digest, err := command.RequestDigest()
	if err != nil {
		return result, err
	}
	metadata, ok := competition.AuditMetadataFromContext(ctx)
	if !ok || metadata.ActorType == "" || metadata.ActorID == "" || metadata.Action != preparationAbortAction || metadata.ResourceType != "preparation" || metadata.ResourceID != command.PreparationID {
		return result, sandbox.ErrConflict
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	if err := lockPreparationAbortCommand(ctx, tx, preparationAbortAction, command.PreparationID, command.IdempotencyKey); err != nil {
		return result, err
	}

	var storedDigest string
	var storedResult []byte
	err = tx.QueryRow(ctx, `SELECT COALESCE(request_digest,''),result FROM competition_commands
		WHERE subject_type=$1 AND subject_id=$2 AND idempotency_key=$3 FOR UPDATE`, preparationAbortAction, command.PreparationID, command.IdempotencyKey).Scan(&storedDigest, &storedResult)
	if err == nil {
		if storedDigest != digest || !json.Valid(storedResult) {
			return result, sandbox.ErrConflict
		}
		if err := json.Unmarshal(storedResult, &result); err != nil {
			return result, fmt.Errorf("decode preparation abort command result: %w", err)
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return result, mapError(err)
	}

	c, err := lockCompetitionForAbort(ctx, tx, command.CompetitionID)
	if err != nil {
		return result, err
	}
	p, err := lockPreparationForAbort(ctx, tx, command.CompetitionID, command.PreparationID)
	if err != nil {
		return result, err
	}
	if c.Version != command.ExpectedCompetitionVersion || p.Version != command.ExpectedPreparationVersion {
		return result, sandbox.ErrConflict
	}
	if c.State != competition.CompetitionPreparing && c.State != competition.CompetitionFailed {
		return result, sandbox.ErrConflict
	}
	if p.State != competition.PreparationPending && p.State != competition.PreparationRunning && p.State != competition.PreparationFailed {
		return result, sandbox.ErrConflict
	}

	itemIDs, err := lockPreparationItemIDs(ctx, tx, p.ID)
	if err != nil {
		return result, err
	}
	if len(itemIDs) != p.ExpectedItems {
		return result, sandbox.ErrConflict
	}
	if err := resolveLegacyPreparationAttempts(ctx, tx, p); err != nil {
		return result, err
	}
	if err := lockPreparationAttemptIDs(ctx, tx, itemIDs); err != nil {
		return result, err
	}
	if err := snapshotPersistedPreparationAttempts(ctx, tx, p.ID, command.RequestedAt); err != nil {
		return result, err
	}
	if err := lockPreparationCleanupTargetIDs(ctx, tx, p.ID); err != nil {
		return result, err
	}

	operationID := "abort:" + p.ID
	var targetCount int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM preparation_cleanup_targets WHERE preparation_id=$1`, p.ID).Scan(&targetCount); err != nil {
		return result, mapError(err)
	}
	if targetCount < 1 {
		return result, sandbox.ErrConflict
	}

	if err := c.BeginAbort(command.RequestedAt); err != nil {
		return result, sandbox.ErrConflict
	}
	if err := p.BeginAbort(command.RequestedAt); err != nil {
		return result, sandbox.ErrConflict
	}
	operation := competition.PreparationAbortOperation{
		ID: operationID, CompetitionID: c.ID, PreparationID: p.ID,
		State: competition.PreparationAbortRunning, RequestDigest: digest, Reason: strings.TrimSpace(command.Reason),
		TargetCount: targetCount, Version: 1, CreatedAt: command.RequestedAt.UTC(), UpdatedAt: command.RequestedAt.UTC(),
	}
	if _, err := tx.Exec(ctx, `INSERT INTO preparation_abort_operations(id,competition_id,preparation_id,state,request_digest,reason,target_count,blocked_count,version,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,0,$8,$9,$9)`, operation.ID, operation.CompetitionID, operation.PreparationID, operation.State, operation.RequestDigest, operation.Reason, operation.TargetCount, operation.Version, operation.CreatedAt); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE preparation_cleanup_targets
		SET abort_operation_id=$1,
		    state='pending',completed_at=NULL,destroy_generation=NULL,retry_destroy=false,
		    blocked_class=NULL,blocked_message=NULL,updated_at=$2
		WHERE preparation_id=$3`, operation.ID, operation.UpdatedAt, p.ID); err != nil {
		return result, mapError(err)
	}
	competitionTag, err := tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5`, c.State, c.Version, c.UpdatedAt, c.ID, command.ExpectedCompetitionVersion)
	if err != nil {
		return result, mapError(err)
	}
	if competitionTag.RowsAffected() != 1 {
		return result, sandbox.ErrConflict
	}
	preparationTag, err := tx.Exec(ctx, `UPDATE preparations SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5`, p.State, p.Version, p.UpdatedAt, p.ID, command.ExpectedPreparationVersion)
	if err != nil {
		return result, mapError(err)
	}
	if preparationTag.RowsAffected() != 1 {
		return result, sandbox.ErrConflict
	}
	if _, err := tx.Exec(ctx, `UPDATE job_intents SET failed_at=$2,error='preparation aborted',claimed_until=NULL,claim_token=NULL
		WHERE dispatched_at IS NULL AND failed_at IS NULL AND job_type IN ('prepare_competition_item','replace_competition_item')
		  AND payload->>'preparation_id'=$1`, p.ID, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	payload, err := json.Marshal(map[string]any{"competition_id": c.ID, "preparation_id": p.ID, "operation_id": operation.ID, "operation_version": operation.Version})
	if err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at)
		VALUES($1,'abort_competition_preparation',$2,$3)`, "competition_abort:"+p.ID, payload, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_type,actor_id,action,resource_type,resource_id,created_at) VALUES($1,$2,$3,$4,$5,$6)`, metadata.ActorType, metadata.ActorID, metadata.Action, metadata.ResourceType, metadata.ResourceID, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	result = competition.AbortPreparationResult{Competition: c, Preparation: p, Operation: operation}
	encoded, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO competition_commands(subject_type,subject_id,idempotency_key,request_digest,result,created_at)
		VALUES($1,$2,$3,$4,$5,$6)`, preparationAbortAction, p.ID, command.IdempotencyKey, digest, encoded, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.AbortPreparationResult{}, mapError(err)
	}
	return result, nil
}

func (s *Store) GetPreparationAbortOperation(ctx context.Context, id string) (competition.PreparationAbortOperation, error) {
	return scanPreparationAbortOperation(s.pool.QueryRow(ctx, `SELECT id,competition_id,preparation_id,state,request_digest,reason,target_count,blocked_count,version,created_at,updated_at,completed_at
		FROM preparation_abort_operations WHERE id=$1`, id))
}

func (s *Store) ListPreparationCleanupTargets(ctx context.Context, operationID string) ([]competition.PreparationCleanupTarget, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,COALESCE(abort_operation_id,''),preparation_id,preparation_item_id,attempt_id,sandbox_id,sandbox_generation,
		COALESCE(destroy_generation,0),retry_destroy,state,COALESCE(blocked_class,''),COALESCE(blocked_message,''),created_at,updated_at,completed_at
		FROM preparation_cleanup_targets WHERE abort_operation_id=$1 ORDER BY id`, operationID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var targets []competition.PreparationCleanupTarget
	for rows.Next() {
		target, err := scanPreparationCleanupTarget(rows)
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, mapError(rows.Err())
}

func (s *Store) ObservePreparationCleanupTarget(ctx context.Context, target competition.PreparationCleanupTarget) (competition.PreparationCleanupObservation, error) {
	var observation competition.PreparationCleanupObservation
	err := s.pool.QueryRow(ctx, `SELECT state,generation FROM sandboxes WHERE id=$1`, target.SandboxID).Scan(&observation.SandboxState, &observation.SandboxGeneration)
	if errors.Is(err, pgx.ErrNoRows) {
		observation.SandboxProvedAbsent = true
	} else if err != nil {
		return observation, mapError(err)
	} else {
		observation.SandboxExists = true
	}
	var released, liveAccess, profiles, values int
	if err := s.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE state IN ('cooling','reusable')),
		(SELECT count(*) FROM access_leases WHERE sandbox_id=$1 AND sandbox_generation=$2 AND state NOT IN ('revoked')),
		(SELECT count(*) FROM access_profiles p JOIN access_leases l ON l.id=p.lease_id WHERE l.sandbox_id=$1 AND l.sandbox_generation=$2)
		 +(SELECT count(*) FROM access_profile_cleanups p JOIN access_leases l ON l.id=p.lease_id WHERE l.sandbox_id=$1 AND l.sandbox_generation=$2),
		(SELECT count(*) FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND state<>'retired')
		FROM network_leases WHERE sandbox_id=$1 AND generation=$2`, target.SandboxID, target.SandboxGeneration).Scan(&released, &liveAccess, &profiles, &values); err != nil {
		return observation, mapError(err)
	}
	observation.NetworkReleased = released == 1
	observation.AccessTerminal = liveAccess == 0
	observation.ProfilesDeleted = profiles == 0
	observation.GeneratedValuesRetired = values == 0
	return observation, nil
}

func (s *Store) ListPreparationCleanupGeneratedValueIDs(ctx context.Context, target competition.PreparationCleanupTarget) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND state<>'retired' ORDER BY id`, target.SandboxID, target.SandboxGeneration)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapError(rows.Err())
}

func (s *Store) MarkPreparationCleanupTargetCleaning(ctx context.Context, targetID string, destroyGeneration int64, now time.Time) error {
	if targetID == "" || destroyGeneration < 1 || now.IsZero() {
		return competition.ErrInvalidAbortRequest
	}
	tag, err := s.pool.Exec(ctx, `UPDATE preparation_cleanup_targets SET state='cleaning',destroy_generation=$2,retry_destroy=false,blocked_class=NULL,blocked_message=NULL,updated_at=$3
		WHERE id=$1 AND state='pending' AND abort_operation_id IS NOT NULL AND sandbox_generation<$2`, targetID, destroyGeneration, now.UTC())
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) MarkPreparationCleanupTargetCleaned(ctx context.Context, targetID string, now time.Time) error {
	if targetID == "" || now.IsZero() {
		return competition.ErrInvalidAbortRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var sandboxID string
	var sandboxGeneration, destroyGeneration int64
	if err := tx.QueryRow(ctx, `SELECT sandbox_id,sandbox_generation,COALESCE(destroy_generation,0)
		FROM preparation_cleanup_targets
		WHERE id=$1 AND state IN ('pending','cleaning') AND abort_operation_id IS NOT NULL
		FOR UPDATE`, targetID).Scan(&sandboxID, &sandboxGeneration, &destroyGeneration); err != nil {
		return mapError(err)
	}
	if destroyGeneration < 1 {
		return sandbox.ErrConflict
	}
	var sandboxDestroyed, networkReleased, accessTerminal, profilesDeleted, valuesRetired bool
	err = tx.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM sandboxes WHERE id=$1 AND generation=$3 AND state='destroyed'),
		(SELECT count(*)=1 FROM network_leases WHERE sandbox_id=$1 AND generation=$2 AND state IN ('cooling','reusable')),
		NOT EXISTS (SELECT 1 FROM access_leases WHERE sandbox_id=$1 AND sandbox_generation=$2 AND state<>'revoked'),
		NOT EXISTS (
			SELECT 1 FROM access_profiles p JOIN access_leases l ON l.id=p.lease_id
			WHERE l.sandbox_id=$1 AND l.sandbox_generation=$2
			UNION ALL
			SELECT 1 FROM access_profile_cleanups p JOIN access_leases l ON l.id=p.lease_id
			WHERE l.sandbox_id=$1 AND l.sandbox_generation=$2
		),
		NOT EXISTS (SELECT 1 FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND state<>'retired')`,
		sandboxID, sandboxGeneration, destroyGeneration).Scan(&sandboxDestroyed, &networkReleased, &accessTerminal, &profilesDeleted, &valuesRetired)
	if err != nil {
		return mapError(err)
	}
	if !sandboxDestroyed || !networkReleased || !accessTerminal || !profilesDeleted || !valuesRetired {
		return sandbox.ErrConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE preparation_cleanup_targets SET state='cleaned',retry_destroy=false,blocked_class=NULL,blocked_message=NULL,updated_at=$2,completed_at=$2
		WHERE id=$1 AND state IN ('pending','cleaning') AND abort_operation_id IS NOT NULL`, targetID, now.UTC())
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return tx.Commit(ctx)
}

func (s *Store) BlockPreparationCleanupTarget(ctx context.Context, targetID, class, message string, now time.Time) error {
	if targetID == "" || class == "" || len(class) > 64 || message == "" || len(message) > 256 || now.IsZero() {
		return competition.ErrInvalidAbortRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var operationID string
	if err := tx.QueryRow(ctx, `SELECT abort_operation_id FROM preparation_cleanup_targets WHERE id=$1 AND state IN ('pending','cleaning') FOR UPDATE`, targetID).Scan(&operationID); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM preparation_abort_operations WHERE id=$1 AND state='aborting' FOR UPDATE`, operationID); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE preparation_cleanup_targets SET state='blocked',blocked_class=$2,blocked_message=$3,retry_destroy=false,updated_at=$4,completed_at=NULL WHERE id=$1`, targetID, class, message, now.UTC()); err != nil {
		return mapError(err)
	}
	var blocked int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM preparation_cleanup_targets WHERE abort_operation_id=$1 AND state='blocked'`, operationID).Scan(&blocked); err != nil {
		return mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE preparation_abort_operations SET state='blocked',blocked_count=$2,version=version+1,updated_at=$3 WHERE id=$1`, operationID, blocked, now.UTC()); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) CompletePreparationAbort(ctx context.Context, operationID string, now time.Time) (competition.AbortPreparationResult, error) {
	var result competition.AbortPreparationResult
	if operationID == "" || now.IsZero() {
		return result, competition.ErrInvalidAbortRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	operation, err := scanPreparationAbortOperation(tx.QueryRow(ctx, `SELECT id,competition_id,preparation_id,state,request_digest,reason,target_count,blocked_count,version,created_at,updated_at,completed_at FROM preparation_abort_operations WHERE id=$1 FOR UPDATE`, operationID))
	if err != nil {
		return result, err
	}
	if operation.State == competition.PreparationAbortDone {
		return s.loadAbortResultTx(ctx, tx, operation)
	}
	if operation.State != competition.PreparationAbortRunning {
		return result, sandbox.ErrConflict
	}
	c, err := lockCompetitionForAbort(ctx, tx, operation.CompetitionID)
	if err != nil {
		return result, err
	}
	p, err := lockPreparationForAbort(ctx, tx, operation.CompetitionID, operation.PreparationID)
	if err != nil {
		return result, err
	}
	if c.State != competition.CompetitionAborting || p.State != competition.PreparationAborting {
		return result, sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT state FROM preparation_cleanup_targets WHERE abort_operation_id=$1 ORDER BY id FOR UPDATE`, operation.ID)
	if err != nil {
		return result, mapError(err)
	}
	var total, clean int
	for rows.Next() {
		var state string
		if err := rows.Scan(&state); err != nil {
			rows.Close()
			return result, mapError(err)
		}
		total++
		if state == string(competition.CleanupTargetCleaned) {
			clean++
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, mapError(err)
	}
	rows.Close()
	if total != operation.TargetCount || clean != total {
		return result, sandbox.ErrConflict
	}
	if err := c.CompleteAbort(now); err != nil {
		return result, sandbox.ErrConflict
	}
	if err := p.CompleteAbort(now); err != nil {
		return result, sandbox.ErrConflict
	}
	if _, err := tx.Exec(ctx, `UPDATE preparation_items SET stage='destroyed',version=version+1,updated_at=$2 WHERE preparation_id=$1 AND stage<>'destroyed'`, p.ID, now.UTC()); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE preparation_attempts pa SET state='destroyed',retired_at=COALESCE(retired_at,$2)
		FROM preparation_items pi WHERE pa.preparation_item_id=pi.id AND pi.preparation_id=$1`, p.ID, now.UTC()); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE competitions SET state=$2,version=$3,updated_at=$4 WHERE id=$1 AND state='aborting'`, c.ID, c.State, c.Version, c.UpdatedAt); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE preparations SET state=$2,version=$3,updated_at=$4 WHERE id=$1 AND state='aborting'`, p.ID, p.State, p.Version, p.UpdatedAt); err != nil {
		return result, mapError(err)
	}
	completedAt := now.UTC()
	operation.State, operation.BlockedCount, operation.Version, operation.UpdatedAt, operation.CompletedAt = competition.PreparationAbortDone, 0, operation.Version+1, completedAt, &completedAt
	if _, err := tx.Exec(ctx, `UPDATE preparation_abort_operations SET state=$2,blocked_count=0,version=$3,updated_at=$4,completed_at=$4 WHERE id=$1 AND state='aborting'`, operation.ID, operation.State, operation.Version, operation.UpdatedAt); err != nil {
		return result, mapError(err)
	}
	result = competition.AbortPreparationResult{Competition: c, Preparation: p, Operation: operation}
	if err := tx.Commit(ctx); err != nil {
		return competition.AbortPreparationResult{}, mapError(err)
	}
	return result, nil
}

func scanPreparationAbortOperation(row interface{ Scan(...any) error }) (competition.PreparationAbortOperation, error) {
	var operation competition.PreparationAbortOperation
	var completed *time.Time
	err := row.Scan(&operation.ID, &operation.CompetitionID, &operation.PreparationID, &operation.State, &operation.RequestDigest, &operation.Reason, &operation.TargetCount, &operation.BlockedCount, &operation.Version, &operation.CreatedAt, &operation.UpdatedAt, &completed)
	if errors.Is(err, pgx.ErrNoRows) {
		return operation, sandbox.ErrNotFound
	}
	operation.CompletedAt = completed
	return operation, mapError(err)
}

func scanPreparationCleanupTarget(row interface{ Scan(...any) error }) (competition.PreparationCleanupTarget, error) {
	var target competition.PreparationCleanupTarget
	var destroyGeneration int64
	err := row.Scan(&target.ID, &target.AbortOperationID, &target.PreparationID, &target.PreparationItemID, &target.AttemptID, &target.SandboxID, &target.SandboxGeneration, &destroyGeneration, &target.RetryDestroy, &target.State, &target.BlockedClass, &target.BlockedMessage, &target.CreatedAt, &target.UpdatedAt, &target.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return target, sandbox.ErrNotFound
	}
	target.DestroyGeneration = destroyGeneration
	return target, mapError(err)
}

func (s *Store) loadAbortResultTx(ctx context.Context, tx pgx.Tx, operation competition.PreparationAbortOperation) (competition.AbortPreparationResult, error) {
	c, err := lockCompetitionForAbort(ctx, tx, operation.CompetitionID)
	if err != nil {
		return competition.AbortPreparationResult{}, err
	}
	p, err := lockPreparationForAbort(ctx, tx, operation.CompetitionID, operation.PreparationID)
	if err != nil {
		return competition.AbortPreparationResult{}, err
	}
	return competition.AbortPreparationResult{Competition: c, Preparation: p, Operation: operation}, nil
}

func (s *Store) RetryPreparationAbort(ctx context.Context, command competition.RetryPreparationAbortCommand) (competition.AbortPreparationResult, error) {
	var result competition.AbortPreparationResult
	if err := command.Validate(); err != nil {
		return result, err
	}
	digest, err := command.RequestDigest()
	if err != nil {
		return result, err
	}
	metadata, ok := competition.AuditMetadataFromContext(ctx)
	if !ok || metadata.Action != "competition.preparation.abort.retry" || metadata.ResourceType != "preparation" || metadata.ResourceID != command.PreparationID {
		return result, sandbox.ErrConflict
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	if err := lockPreparationAbortCommand(ctx, tx, "competition.preparation.abort.retry", command.PreparationID, command.IdempotencyKey); err != nil {
		return result, err
	}
	var storedDigest string
	var stored []byte
	err = tx.QueryRow(ctx, `SELECT COALESCE(request_digest,''),result FROM competition_commands WHERE subject_type='competition.preparation.abort.retry' AND subject_id=$1 AND idempotency_key=$2 FOR UPDATE`, command.PreparationID, command.IdempotencyKey).Scan(&storedDigest, &stored)
	if err == nil {
		if storedDigest != digest || !json.Valid(stored) {
			return result, sandbox.ErrConflict
		}
		if err := json.Unmarshal(stored, &result); err != nil {
			return result, err
		}
		return result, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return result, mapError(err)
	}
	c, err := lockCompetitionForAbort(ctx, tx, command.CompetitionID)
	if err != nil {
		return result, err
	}
	p, err := lockPreparationForAbort(ctx, tx, command.CompetitionID, command.PreparationID)
	if err != nil {
		return result, err
	}
	operation, err := scanPreparationAbortOperation(tx.QueryRow(ctx, `SELECT id,competition_id,preparation_id,state,request_digest,reason,target_count,blocked_count,version,created_at,updated_at,completed_at FROM preparation_abort_operations WHERE id=$1 AND preparation_id=$2 FOR UPDATE`, command.OperationID, p.ID))
	if err != nil {
		return result, err
	}
	if c.Version != command.ExpectedCompetitionVersion || p.Version != command.ExpectedPreparationVersion || operation.Version != command.ExpectedOperationVersion || c.State != competition.CompetitionAborting || p.State != competition.PreparationAborting || operation.State != competition.PreparationAbortBlocked {
		return result, sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT id,blocked_class FROM preparation_cleanup_targets WHERE abort_operation_id=$1 AND state='blocked' ORDER BY id FOR UPDATE`, operation.ID)
	if err != nil {
		return result, mapError(err)
	}
	type blockedTarget struct{ id, class string }
	var blocked []blockedTarget
	for rows.Next() {
		var target blockedTarget
		if err := rows.Scan(&target.id, &target.class); err != nil {
			rows.Close()
			return result, mapError(err)
		}
		blocked = append(blocked, target)
	}
	rows.Close()
	if len(blocked) == 0 {
		return result, sandbox.ErrConflict
	}
	for _, target := range blocked {
		if _, err := tx.Exec(ctx, `UPDATE preparation_cleanup_targets SET state='pending',destroy_generation=NULL,retry_destroy=($2='destroy_failed'),blocked_class=NULL,blocked_message=NULL,completed_at=NULL,updated_at=$3 WHERE id=$1`, target.id, target.class, command.RequestedAt.UTC()); err != nil {
			return result, mapError(err)
		}
	}
	operation.State, operation.BlockedCount, operation.Version, operation.UpdatedAt = competition.PreparationAbortRunning, 0, operation.Version+1, command.RequestedAt.UTC()
	if _, err := tx.Exec(ctx, `UPDATE preparation_abort_operations SET state='aborting',blocked_count=0,version=$2,updated_at=$3 WHERE id=$1 AND state='blocked'`, operation.ID, operation.Version, operation.UpdatedAt); err != nil {
		return result, mapError(err)
	}
	payload, err := json.Marshal(map[string]any{"competition_id": c.ID, "preparation_id": p.ID, "operation_id": operation.ID, "operation_version": operation.Version})
	if err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'abort_competition_preparation',$2,$3)
		ON CONFLICT (job_key) DO UPDATE SET payload=EXCLUDED.payload,created_at=EXCLUDED.created_at,claimed_until=NULL,claim_token=NULL,dispatched_at=NULL,failed_at=NULL,error=NULL`, "competition_abort:"+p.ID, payload, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_type,actor_id,action,resource_type,resource_id,created_at) VALUES($1,$2,$3,$4,$5,$6)`, metadata.ActorType, metadata.ActorID, metadata.Action, metadata.ResourceType, metadata.ResourceID, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	result = competition.AbortPreparationResult{Competition: c, Preparation: p, Operation: operation}
	encoded, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO competition_commands(subject_type,subject_id,idempotency_key,request_digest,result,created_at) VALUES('competition.preparation.abort.retry',$1,$2,$3,$4,$5)`, p.ID, command.IdempotencyKey, digest, encoded, command.RequestedAt.UTC()); err != nil {
		return result, mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.AbortPreparationResult{}, mapError(err)
	}
	return result, nil
}

func lockPreparationAbortCommand(ctx context.Context, tx pgx.Tx, action, preparationID, idempotencyKey string) error {
	identity := fmt.Sprintf("%d:%s%d:%s%d:%s", len(action), action, len(preparationID), preparationID, len(idempotencyKey), idempotencyKey)
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, identity)
	return mapError(err)
}

func lockCompetitionForAbort(ctx context.Context, tx pgx.Tx, id string) (competition.Competition, error) {
	var c competition.Competition
	var frozen, opened, ended, retain *time.Time
	err := tx.QueryRow(ctx, `SELECT id,name,state,version,created_at,updated_at,frozen_at,opened_at,ended_at,retain_until FROM competitions WHERE id=$1 FOR UPDATE`, id).
		Scan(&c.ID, &c.Name, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &frozen, &opened, &ended, &retain)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, sandbox.ErrNotFound
	}
	c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil = frozen, opened, ended, retain
	return c, mapError(err)
}

func lockPreparationForAbort(ctx context.Context, tx pgx.Tx, competitionID, preparationID string) (competition.Preparation, error) {
	var p competition.Preparation
	err := tx.QueryRow(ctx, `SELECT id,competition_id,frozen_version,state,version,preflight_id,expected_items,created_at,updated_at
		FROM preparations WHERE id=$1 AND competition_id=$2 FOR UPDATE`, preparationID, competitionID).
		Scan(&p.ID, &p.CompetitionID, &p.FrozenVersion, &p.State, &p.Version, &p.PreflightID, &p.ExpectedItems, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, sandbox.ErrNotFound
	}
	return p, mapError(err)
}

func lockPreparationItemIDs(ctx context.Context, tx pgx.Tx, preparationID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_items WHERE preparation_id=$1 ORDER BY id FOR UPDATE`, preparationID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapError(rows.Err())
}

func lockPreparationAttemptIDs(ctx context.Context, tx pgx.Tx, itemIDs []string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_attempts WHERE preparation_item_id=ANY($1::text[]) ORDER BY id FOR UPDATE`, itemIDs)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return mapError(err)
		}
	}
	return mapError(rows.Err())
}

func lockPreparationCleanupTargetIDs(ctx context.Context, tx pgx.Tx, preparationID string) error {
	rows, err := tx.Query(ctx, `SELECT id FROM preparation_cleanup_targets WHERE preparation_id=$1 ORDER BY id FOR UPDATE`, preparationID)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return mapError(err)
		}
	}
	return mapError(rows.Err())
}

func snapshotPersistedPreparationAttempts(ctx context.Context, tx pgx.Tx, preparationID string, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO preparation_cleanup_targets(
		id,preparation_id,preparation_item_id,attempt_id,sandbox_id,sandbox_generation,state,created_at,updated_at,completed_at)
		SELECT 'cleanup:'||pa.id,pi.preparation_id,pa.preparation_item_id,pa.id,pa.sandbox_id,pa.sandbox_generation,
		       CASE WHEN s.state='destroyed' AND nl.state IN ('cooling','reusable') THEN 'cleaned' ELSE 'pending' END,
		       pa.created_at,$2::timestamptz,
		       CASE WHEN s.state='destroyed' AND nl.state IN ('cooling','reusable') THEN $2::timestamptz ELSE NULL::timestamptz END
		FROM preparation_attempts pa
		JOIN preparation_items pi ON pi.id=pa.preparation_item_id
		JOIN sandboxes s ON s.id=pa.sandbox_id
		LEFT JOIN network_leases nl ON nl.sandbox_id=pa.sandbox_id AND nl.generation=pa.sandbox_generation
		WHERE pi.preparation_id=$1
		ON CONFLICT (attempt_id) DO NOTHING`, preparationID, now.UTC())
	return mapError(err)
}

// resolveLegacyPreparationAttempts recovers only the original pilot naming
// algorithm. It never searches by Revision wildcard: every candidate must be
// the frozen Challenge Revision plus the sorted Competition Team ordinal and
// must have exactly one recoverable network generation with no other owner.
func resolveLegacyPreparationAttempts(ctx context.Context, tx pgx.Tx, p competition.Preparation) error {
	rows, err := tx.Query(ctx, `SELECT id,team_id,challenge_id,stage,created_at
		FROM preparation_items
		WHERE preparation_id=$1 AND (sandbox_id IS NULL OR attempt < 1)
		ORDER BY id FOR UPDATE`, p.ID)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	type legacyItem struct {
		id, teamID, challengeID string
		stage                   competition.PreparationStage
		createdAt               time.Time
	}
	var items []legacyItem
	for rows.Next() {
		var item legacyItem
		if err := rows.Scan(&item.id, &item.teamID, &item.challengeID, &item.stage, &item.createdAt); err != nil {
			return mapError(err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return mapError(err)
	}
	for _, item := range items {
		var ordinal int64
		var revisionID string
		err := tx.QueryRow(ctx, `SELECT ranked.ordinal,cc.revision_id
			FROM (SELECT team_id,row_number() OVER (ORDER BY team_id) AS ordinal
			      FROM competition_teams WHERE competition_id=$1) ranked
			JOIN competition_challenges cc ON cc.competition_id=$1
			WHERE ranked.team_id=$2 AND cc.challenge_id=$3`, p.CompetitionID, item.teamID, item.challengeID).Scan(&ordinal, &revisionID)
		if errors.Is(err, pgx.ErrNoRows) {
			return sandbox.ErrConflict
		}
		if err != nil {
			return mapError(err)
		}
		candidateID := fmt.Sprintf("%s-%03d", revisionID, ordinal)
		var candidateRevision string
		var candidateState sandbox.SandboxState
		var candidateGeneration int64
		var candidateCreated time.Time
		if err := tx.QueryRow(ctx, `SELECT revision_id,state,generation,created_at FROM sandboxes WHERE id=$1 FOR UPDATE`, candidateID).
			Scan(&candidateRevision, &candidateState, &candidateGeneration, &candidateCreated); errors.Is(err, pgx.ErrNoRows) {
			return sandbox.ErrConflict
		} else if err != nil {
			return mapError(err)
		}
		if candidateRevision != revisionID || candidateCreated.Before(p.CreatedAt) || candidateState == sandbox.SandboxDestroyFailed {
			return sandbox.ErrConflict
		}
		leaseRows, err := tx.Query(ctx, `SELECT generation FROM network_leases WHERE sandbox_id=$1 ORDER BY generation FOR UPDATE`, candidateID)
		if err != nil {
			return mapError(err)
		}
		var leaseGenerations []int64
		for leaseRows.Next() {
			var generation int64
			if err := leaseRows.Scan(&generation); err != nil {
				leaseRows.Close()
				return mapError(err)
			}
			leaseGenerations = append(leaseGenerations, generation)
		}
		leaseRows.Close()
		if len(leaseGenerations) != 1 {
			return sandbox.ErrConflict
		}
		generation := leaseGenerations[0]
		if candidateGeneration != generation && !(candidateGeneration == generation+1 && (candidateState == sandbox.SandboxDestroying || candidateState == sandbox.SandboxDestroyed)) {
			return sandbox.ErrConflict
		}
		var assignments, attempts, targets int
		if err := tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM assignments WHERE sandbox_id=$1),
			(SELECT count(*) FROM preparation_attempts WHERE sandbox_id=$1),
			(SELECT count(*) FROM preparation_cleanup_targets WHERE sandbox_id=$1)`, candidateID).Scan(&assignments, &attempts, &targets); err != nil {
			return mapError(err)
		}
		if assignments != 0 || attempts != 0 || targets != 0 {
			return sandbox.ErrConflict
		}
		attemptID := item.id + "/attempt-1"
		if _, err := tx.Exec(ctx, `UPDATE preparation_items SET sandbox_id=$1,sandbox_generation=$2,attempt=1,updated_at=$3 WHERE id=$4 AND preparation_id=$5 AND sandbox_id IS NULL`, candidateID, generation, item.createdAt.UTC(), item.id, p.ID); err != nil {
			return mapError(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO preparation_attempts(id,preparation_item_id,attempt,sandbox_id,sandbox_generation,state,created_at) VALUES($1,$2,1,$3,$4,$5,$6)`, attemptID, item.id, candidateID, generation, item.stage, item.createdAt.UTC()); err != nil {
			return mapError(err)
		}
	}
	return nil
}
