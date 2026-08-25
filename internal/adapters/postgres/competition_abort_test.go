package postgres

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestBeginPreparationAbortAtomicallyFencesAndSnapshotsEveryAttempt(t *testing.T) {
	store := testStore(t)
	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: "prep-abort-atomic",
	})
	now := time.Date(2026, 8, 18, 11, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-atomic", now)
	command := competition.AbortPreparationCommand{
		CompetitionID: c.ID, PreparationID: p.ID,
		ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version,
		Reason: "operator cancelled failed setup", IdempotencyKey: "abort-atomic-request", RequestedAt: now.Add(5 * time.Minute),
	}

	result, err := store.BeginPreparationAbort(ctx, command)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionAborting, result.Competition.State)
	require.Equal(t, competition.PreparationAborting, result.Preparation.State)
	require.Equal(t, competition.PreparationAbortRunning, result.Operation.State)
	require.Equal(t, 4, result.Operation.TargetCount)

	var targets, intents, audits, commands, openPreparationJobs int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_cleanup_targets WHERE preparation_id=$1 AND abort_operation_id=$2`, p.ID, result.Operation.ID).Scan(&targets))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_type='abort_competition_preparation' AND payload->>'operation_id'=$1`, result.Operation.ID).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action='competition.preparation.abort' AND resource_id=$1`, p.ID).Scan(&audits))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM competition_commands WHERE subject_type='competition.preparation.abort' AND subject_id=$1 AND idempotency_key=$2 AND request_digest=$3`, p.ID, command.IdempotencyKey, result.Operation.RequestDigest).Scan(&commands))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE dispatched_at IS NULL AND failed_at IS NULL AND job_type IN ('prepare_competition_item','replace_competition_item') AND payload->>'preparation_id'=$1`, p.ID).Scan(&openPreparationJobs))
	require.Equal(t, 4, targets)
	require.Equal(t, 1, intents)
	require.Equal(t, 1, audits)
	require.Equal(t, 1, commands)
	require.Zero(t, openPreparationJobs, "abort fence closes undispatched item and replacement work")
}

func TestBeginPreparationAbortReplaysSameDigestAndRejectsChangedRequest(t *testing.T) {
	store := testStore(t)
	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: "prep-abort-replay",
	})
	now := time.Date(2026, 8, 18, 12, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-replay", now)
	command := competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "same-key", RequestedAt: now.Add(time.Minute)}

	first, err := store.BeginPreparationAbort(ctx, command)
	require.NoError(t, err)
	replayed := command
	replayed.RequestedAt = now.Add(2 * time.Minute)
	second, err := store.BeginPreparationAbort(ctx, replayed)
	require.NoError(t, err)
	require.Equal(t, first, second)

	changed := command
	changed.Reason = "different reason"
	changed.RequestedAt = now.Add(3 * time.Minute)
	_, err = store.BeginPreparationAbort(ctx, changed)
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestBeginPreparationAbortConcurrentReplayReturnsOneStableResult(t *testing.T) {
	store := testStore(t)
	now := time.Date(2026, 8, 18, 12, 30, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-concurrent-replay", now)
	command := competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "concurrent-key", RequestedAt: now.Add(time.Minute)}

	results := make([]competition.AbortPreparationResult, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: p.ID})
			results[index], errs[index] = store.BeginPreparationAbort(ctx, command)
		}(i)
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, results[0], results[1])

	var operations, intents, commands int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM preparation_abort_operations WHERE preparation_id=$1`, p.ID).Scan(&operations))
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM job_intents WHERE job_type='abort_competition_preparation' AND payload->>'preparation_id'=$1`, p.ID).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM competition_commands WHERE subject_type='competition.preparation.abort' AND subject_id=$1 AND idempotency_key=$2`, p.ID, command.IdempotencyKey).Scan(&commands))
	require.Equal(t, 1, operations)
	require.Equal(t, 1, intents)
	require.Equal(t, 1, commands)
}

func TestBeginPreparationAbortRejectsReadyCompetitionWithoutSideEffects(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 18, 13, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-ready", now)
	items, err := store.ListPreparationItems(ctx, p.ID)
	require.NoError(t, err)
	for _, item := range items {
		item.Stage = competition.StageReady
		item.Version++
		item.UpdatedAt = now.Add(4 * time.Minute)
		require.NoError(t, store.UpdatePreparationItem(ctx, item, item.Version-1))
	}
	require.NoError(t, p.MarkReady(4, 4, now.Add(5*time.Minute)))
	require.NoError(t, c.MarkReady(4, 4, now.Add(5*time.Minute)))
	require.NoError(t, store.UpdatePreparation(ctx, p, p.Version-1))
	require.NoError(t, store.UpdateCompetition(ctx, c, c.Version-1))

	_, err = store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "not allowed", IdempotencyKey: "ready-abort", RequestedAt: now.Add(6 * time.Minute)})
	require.ErrorIs(t, err, sandbox.ErrConflict)
	var operations int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM preparation_abort_operations WHERE preparation_id=$1`, p.ID).Scan(&operations))
	require.Zero(t, operations)
}

func TestPreparationAbortCoordinatorCompletesPendingAttemptsThroughGenericDestroy(t *testing.T) {
	store := testStore(t)
	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: "prep-abort-coordinate"})
	now := time.Date(2026, 8, 18, 14, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-coordinate", now)
	result, err := store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "coordinate", RequestedAt: now.Add(time.Minute)})
	require.NoError(t, err)
	coordinator := &competition.PreparationAbortCoordinator{Store: store, Destroyer: store, Values: noOpGeneratedValueRetirer{}, Ingress: noOpIngressCleanupObserver{}, Now: func() time.Time { return now.Add(2 * time.Minute) }}

	for range 4 {
		err = coordinator.Run(context.Background(), result.Operation.ID)
		var retry *sandbox.RetryAfterError
		require.ErrorAs(t, err, &retry)
	}
	require.NoError(t, coordinator.Run(context.Background(), result.Operation.ID))

	gotOperation, err := store.GetPreparationAbortOperation(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	require.Equal(t, competition.PreparationAbortDone, gotOperation.State)
	gotCompetition, err := store.GetCompetition(context.Background(), c.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CompetitionAborted, gotCompetition.State)
	gotPreparation, err := store.GetPreparation(context.Background(), p.ID)
	require.NoError(t, err)
	require.Equal(t, competition.PreparationAborted, gotPreparation.State)
	targets, err := store.ListPreparationCleanupTargets(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	require.Len(t, targets, 4)
	for _, target := range targets {
		require.Equal(t, competition.CleanupTargetCleaned, target.State)
	}
	require.NoError(t, coordinator.Run(context.Background(), result.Operation.ID), "completed abort redelivery must be idempotent")
}

type noOpGeneratedValueRetirer struct{}

func (noOpGeneratedValueRetirer) Retire(context.Context, string) error { return nil }

type noOpIngressCleanupObserver struct{}

func (noOpIngressCleanupObserver) ObserveCleanupLease(context.Context, string) (bool, bool, error) {
	return false, false, nil
}

func TestRetryPreparationAbortRearmsOnlyBlockedTargets(t *testing.T) {
	store := testStore(t)
	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: "prep-abort-retry"})
	now := time.Date(2026, 8, 18, 15, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-retry", now)
	result, err := store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "begin", RequestedAt: now.Add(time.Minute)})
	require.NoError(t, err)
	targets, err := store.ListPreparationCleanupTargets(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	require.NoError(t, store.BlockPreparationCleanupTarget(context.Background(), targets[0].ID, competition.AbortBlockDestroyFailed, "destroy failed", now.Add(2*time.Minute)))
	require.NoError(t, store.MarkPreparationCleanupTargetCleaning(context.Background(), targets[1].ID, targets[1].SandboxGeneration+1, now.Add(2*time.Minute)))
	blocked, err := store.GetPreparationAbortOperation(context.Background(), result.Operation.ID)
	require.NoError(t, err)

	retryContext := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort.retry", ResourceType: "preparation", ResourceID: p.ID})
	retried, err := store.RetryPreparationAbort(retryContext, competition.RetryPreparationAbortCommand{
		CompetitionID: c.ID, PreparationID: p.ID, OperationID: blocked.ID,
		ExpectedCompetitionVersion: result.Competition.Version, ExpectedPreparationVersion: result.Preparation.Version, ExpectedOperationVersion: blocked.Version,
		IdempotencyKey: "retry-one", RequestedAt: now.Add(3 * time.Minute),
	})
	require.NoError(t, err)
	require.Equal(t, competition.PreparationAbortRunning, retried.Operation.State)
	replayedCommand := competition.RetryPreparationAbortCommand{
		CompetitionID: c.ID, PreparationID: p.ID, OperationID: blocked.ID,
		ExpectedCompetitionVersion: result.Competition.Version, ExpectedPreparationVersion: result.Preparation.Version, ExpectedOperationVersion: blocked.Version,
		IdempotencyKey: "retry-one", RequestedAt: now.Add(4 * time.Minute),
	}
	replayed, err := store.RetryPreparationAbort(retryContext, replayedCommand)
	require.NoError(t, err)
	require.Equal(t, retried, replayed)
	changed := replayedCommand
	changed.ExpectedOperationVersion++
	changed.RequestedAt = now.Add(5 * time.Minute)
	_, err = store.RetryPreparationAbort(retryContext, changed)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	targets, err = store.ListPreparationCleanupTargets(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	require.Equal(t, competition.CleanupTargetPending, targets[0].State)
	require.True(t, targets[0].RetryDestroy)
	require.Equal(t, competition.CleanupTargetCleaning, targets[1].State)
	for _, untouched := range targets[2:] {
		require.Equal(t, competition.CleanupTargetPending, untouched.State)
		require.False(t, untouched.RetryDestroy)
	}
}

func TestPreparationAbortMetricsExposeOperationTargetAndBlockClass(t *testing.T) {
	store := testStore(t)
	body, err := store.PrometheusMetrics(context.Background())
	require.NoError(t, err)
	require.Contains(t, body, "# HELP cyberfield_preparation_aborts")
	require.Contains(t, body, "# HELP cyberfield_preparation_abort_targets")
	require.Contains(t, body, "# HELP cyberfield_preparation_abort_blocks")
}

func TestPreparationCleanupCannotCompleteWhileResidueExists(t *testing.T) {
	store := testStore(t)
	now := time.Date(2026, 8, 18, 16, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-residue", now)
	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: p.ID})
	result, err := store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "residue", RequestedAt: now.Add(time.Minute)})
	require.NoError(t, err)
	targets, err := store.ListPreparationCleanupTargets(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	target := targets[0]
	destroyed, err := store.RequestDestroy(context.Background(), target.SandboxID, false)
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxDestroyed, destroyed.State())
	require.NoError(t, store.MarkPreparationCleanupTargetCleaning(context.Background(), target.ID, destroyed.Generation(), now.Add(2*time.Minute)))

	_, err = store.Pool().Exec(context.Background(), `INSERT INTO access_leases(id,sandbox_id,sandbox_generation,client_public_key,key_fingerprint,client_address,sandbox_cidr,state,expires_at,version,created_at,updated_at)
		VALUES('al-abort-residue',$1,$2,'test-public-key','test-fingerprint','10.250.0.2','10.0.0.0/24','active',$3,1,$4,$4)`, target.SandboxID, target.SandboxGeneration, now.Add(time.Hour), now)
	require.NoError(t, err)
	require.ErrorIs(t, store.MarkPreparationCleanupTargetCleaned(context.Background(), target.ID, now.Add(3*time.Minute)), sandbox.ErrConflict)

	_, err = store.Pool().Exec(context.Background(), `UPDATE access_leases SET state='revoked',revoked_at=$2,updated_at=$2 WHERE id=$1`, "al-abort-residue", now.Add(4*time.Minute))
	require.NoError(t, err)
	_, err = store.Pool().Exec(context.Background(), `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES(repeat('a',64),$1,'','profile-ref',$2,$3)`, "al-abort-residue", now.Add(time.Hour), now)
	require.NoError(t, err)
	require.ErrorIs(t, store.MarkPreparationCleanupTargetCleaned(context.Background(), target.ID, now.Add(5*time.Minute)), sandbox.ErrConflict)

	_, err = store.Pool().Exec(context.Background(), `DELETE FROM access_profiles WHERE lease_id=$1`, "al-abort-residue")
	require.NoError(t, err)
	_, err = store.Pool().Exec(context.Background(), `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at)
		VALUES('value-abort-residue',$1,$2,'canary','canary','value-ref',repeat('b',64),repeat('c',64),'active',$3)`, target.SandboxID, target.SandboxGeneration, now)
	require.NoError(t, err)
	require.ErrorIs(t, store.MarkPreparationCleanupTargetCleaned(context.Background(), target.ID, now.Add(6*time.Minute)), sandbox.ErrConflict)

	_, err = store.Pool().Exec(context.Background(), `UPDATE generated_value_instances SET state='retired',retired_at=$2 WHERE id=$1`, "value-abort-residue", now.Add(7*time.Minute))
	require.NoError(t, err)
	require.NoError(t, store.MarkPreparationCleanupTargetCleaned(context.Background(), target.ID, now.Add(8*time.Minute)))
}

func TestPreparationAbortFencesDirectReplacementRequests(t *testing.T) {
	store := testStore(t)
	now := time.Date(2026, 8, 18, 17, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-replacement-fence", now)
	items, err := store.ListPreparationItems(context.Background(), p.ID)
	require.NoError(t, err)
	item := items[0]
	item.Stage = competition.StageFailed
	item.FailureClass = "test_failure"
	item.FailureMessage = "replacement candidate"
	item.Version++
	item.UpdatedAt = now.Add(5 * time.Minute)
	require.NoError(t, store.UpdatePreparationItem(context.Background(), item, item.Version-1))

	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: p.ID})
	_, err = store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "cancel", IdempotencyKey: "replacement-fence", RequestedAt: now.Add(6 * time.Minute)})
	require.NoError(t, err)

	err = store.RequestPreparationReplacement(context.Background(), c.ID, p.ID, item.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	var openReplacementJobs int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM job_intents WHERE failed_at IS NULL AND job_type='replace_competition_item' AND payload->>'preparation_id'=$1`, p.ID).Scan(&openReplacementJobs))
	require.Zero(t, openReplacementJobs)
}

func TestBeginPreparationAbortRecoversExactLegacySandboxIdentity(t *testing.T) {
	store := testStore(t)
	now := time.Date(2026, 8, 18, 18, 0, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-legacy-exact", now)
	items, err := store.ListPreparationItems(context.Background(), p.ID)
	require.NoError(t, err)
	item := items[0]
	teams, err := store.ListCompetitionTeams(context.Background(), c.ID)
	require.NoError(t, err)
	challenges, err := store.ListCompetitionChallenges(context.Background(), c.ID)
	require.NoError(t, err)
	teamOrdinal := 0
	for index, team := range teams {
		if team.ID == item.TeamID {
			teamOrdinal = index + 1
		}
	}
	var revisionID string
	for _, challenge := range challenges {
		if challenge.ID == item.ChallengeID {
			revisionID = challenge.RevisionID
		}
	}
	require.Positive(t, teamOrdinal)
	require.NotEmpty(t, revisionID)
	revision, err := store.GetRevision(context.Background(), revisionID)
	require.NoError(t, err)
	legacyID := fmt.Sprintf("%s-%03d", revisionID, teamOrdinal)
	legacy, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: legacyID, RevisionID: revision.ID, Provider: revision.Provider,
		Generation: 1, State: sandbox.SandboxPending,
		CreatedAt: p.CreatedAt.Add(time.Minute), UpdatedAt: p.CreatedAt.Add(time.Minute),
	})
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{legacy}))

	_, err = store.Pool().Exec(context.Background(), `DELETE FROM preparation_attempts WHERE preparation_item_id=$1`, item.ID)
	require.NoError(t, err)
	_, err = store.Pool().Exec(context.Background(), `UPDATE preparation_items SET sandbox_id=NULL,sandbox_generation=NULL,attempt=0,stage='pending' WHERE id=$1`, item.ID)
	require.NoError(t, err)

	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: p.ID})
	result, err := store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "recover legacy", IdempotencyKey: "legacy-exact", RequestedAt: now.Add(10 * time.Minute)})
	require.NoError(t, err)
	targets, err := store.ListPreparationCleanupTargets(context.Background(), result.Operation.ID)
	require.NoError(t, err)
	var found bool
	for _, target := range targets {
		if target.PreparationItemID == item.ID {
			found = true
			require.Equal(t, legacyID, target.SandboxID)
			require.Equal(t, int64(1), target.SandboxGeneration)
		}
	}
	require.True(t, found)
}

func TestBeginPreparationAbortRejectsLegacySandboxOlderThanPreparation(t *testing.T) {
	store := testStore(t)
	now := time.Date(2026, 8, 18, 18, 30, 0, 0, time.UTC)
	c, p := seedRunningPreparation(t, store, "abort-legacy-old", now)
	items, err := store.ListPreparationItems(context.Background(), p.ID)
	require.NoError(t, err)
	item := items[0]
	teams, err := store.ListCompetitionTeams(context.Background(), c.ID)
	require.NoError(t, err)
	challenges, err := store.ListCompetitionChallenges(context.Background(), c.ID)
	require.NoError(t, err)
	teamOrdinal := 0
	for index, team := range teams {
		if team.ID == item.TeamID {
			teamOrdinal = index + 1
		}
	}
	var revisionID string
	for _, challenge := range challenges {
		if challenge.ID == item.ChallengeID {
			revisionID = challenge.RevisionID
		}
	}
	revision, err := store.GetRevision(context.Background(), revisionID)
	require.NoError(t, err)
	legacyID := fmt.Sprintf("%s-%03d", revisionID, teamOrdinal)
	legacy, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: legacyID, RevisionID: revision.ID, Provider: revision.Provider,
		Generation: 1, State: sandbox.SandboxPending,
		CreatedAt: p.CreatedAt.Add(-time.Minute), UpdatedAt: p.CreatedAt.Add(-time.Minute),
	})
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{legacy}))
	_, err = store.Pool().Exec(context.Background(), `DELETE FROM preparation_attempts WHERE preparation_item_id=$1`, item.ID)
	require.NoError(t, err)
	_, err = store.Pool().Exec(context.Background(), `UPDATE preparation_items SET sandbox_id=NULL,sandbox_generation=NULL,attempt=0,stage='pending' WHERE id=$1`, item.ID)
	require.NoError(t, err)

	ctx := competition.WithAuditMetadata(context.Background(), competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: p.ID})
	_, err = store.BeginPreparationAbort(ctx, competition.AbortPreparationCommand{CompetitionID: c.ID, PreparationID: p.ID, ExpectedCompetitionVersion: c.Version, ExpectedPreparationVersion: p.Version, Reason: "recover legacy", IdempotencyKey: "legacy-old", RequestedAt: now.Add(10 * time.Minute)})
	require.ErrorIs(t, err, sandbox.ErrConflict)
	var operations int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM preparation_abort_operations WHERE preparation_id=$1`, p.ID).Scan(&operations))
	require.Zero(t, operations)
}

func seedRunningPreparation(t *testing.T, store *Store, prefix string, now time.Time) (competition.Competition, competition.Preparation) {
	t.Helper()
	ctx := context.Background()
	c, teams, challenges := seedCompetitionMatrix(t, store, prefix, now)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, store.UpdateCompetition(ctx, c, c.Version-1))
	report := passingPreflight("preflight-"+prefix, c.Version, now.Add(2*time.Minute))
	require.NoError(t, store.SavePreflight(ctx, c.ID, report))
	p, err := competition.NewPreparation("prep-"+prefix, c.ID, c.Version, 4, report.ID, now.Add(3*time.Minute))
	require.NoError(t, err)
	require.NoError(t, c.BeginPreparation(true, now.Add(3*time.Minute)))
	require.NoError(t, store.BeginCompetitionPreparation(ctx, c, p, teams, challenges, c.Version-1))
	require.NoError(t, p.Start(now.Add(4*time.Minute)))
	require.NoError(t, store.UpdatePreparation(ctx, p, p.Version-1))
	return c, p
}
