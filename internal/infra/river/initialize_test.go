package river

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

func TestInitializationJobsUseExecutionLaneQueues(t *testing.T) {
	parallel := InitializeArgs{SandboxID: "box", Generation: 1, Lane: competition.PreparationLaneParallel}
	serialized := parallel
	serialized.Lane = competition.PreparationLaneSerialized
	require.Equal(t, "competition-parallel", parallel.InsertOpts().Queue)
	require.Equal(t, "competition-serialized", serialized.InsertOpts().Queue)
}

func TestInitializationArgsAreUniqueBySandboxAndGeneration(t *testing.T) {
	initialize := InitializeArgs{SandboxID: "box-a", Generation: 2}
	verify := VerifyArgs{SandboxID: "box-a", Generation: 2}

	require.Equal(t, "initialize_sandbox", initialize.Kind())
	require.Equal(t, "verify_sandbox", verify.Kind())
	require.True(t, initialize.InsertOpts().UniqueOpts.ByArgs)
	require.True(t, verify.InsertOpts().UniqueOpts.ByArgs)
}

func TestInitializationArgsAreUniqueOnlyWhileJobIsActive(t *testing.T) {
	want := []rivertype.JobState{
		rivertype.JobStateAvailable,
		rivertype.JobStatePending,
		rivertype.JobStateRetryable,
		rivertype.JobStateRunning,
		rivertype.JobStateScheduled,
	}

	require.Equal(t, want, InitializeArgs{}.InsertOpts().UniqueOpts.ByState)
	require.Equal(t, want, VerifyArgs{}.InsertOpts().UniqueOpts.ByState)
	require.NotContains(t, want, rivertype.JobStateCompleted)
}

func TestCompletedInitializationJobDoesNotBlockSameGenerationReinsert(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	dsn = testdb.IsolatedDSN(t, dsn)
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	require.NoError(t, err)
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	require.NoError(t, err)
	client, err := river.NewClient(driver, &river.Config{})
	require.NoError(t, err)
	args := InitializeArgs{SandboxID: "box-a", Generation: 1}
	first, err := client.Insert(ctx, args, nil)
	require.NoError(t, err)
	duplicate, err := client.Insert(ctx, args, nil)
	require.NoError(t, err)
	require.True(t, duplicate.UniqueSkippedAsDuplicate)
	require.Equal(t, first.Job.ID, duplicate.Job.ID)
	_, err = pool.Exec(ctx, `UPDATE river_job SET state='completed',finalized_at=now() WHERE id=$1`, first.Job.ID)
	require.NoError(t, err)
	reinserted, err := client.Insert(ctx, args, nil)
	require.NoError(t, err)
	require.False(t, reinserted.UniqueSkippedAsDuplicate)
	require.NotEqual(t, first.Job.ID, reinserted.Job.ID)
}

func TestInitializationWorkersTranslateWorkflowResults(t *testing.T) {
	initialize := NewInitializeWorker(func(context.Context, initialization.InitializationJob) error { return initialization.ErrDiscard })
	require.NoError(t, initialize.run(context.Background(), InitializeArgs{SandboxID: "box-a", Generation: 1}))

	verify := NewVerifyWorker(func(context.Context, initialization.VerificationJob) error {
		return &initialization.RetryAfterError{After: 3 * time.Second, Cause: errors.New("transient")}
	})
	err := verify.run(context.Background(), VerifyArgs{SandboxID: "box-a", Generation: 1})
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.Equal(t, 3*time.Second, snooze.Duration)
}

func TestInitializationWorkersPassOnlyIdentity(t *testing.T) {
	var initialized initialization.InitializationJob
	var verified initialization.VerificationJob
	require.NoError(t, NewInitializeWorker(func(_ context.Context, job initialization.InitializationJob) error {
		initialized = job
		return nil
	}).run(context.Background(), InitializeArgs{SandboxID: "box-a", Generation: 7}))
	require.NoError(t, NewVerifyWorker(func(_ context.Context, job initialization.VerificationJob) error {
		verified = job
		return nil
	}).run(context.Background(), VerifyArgs{SandboxID: "box-a", Generation: 7}))
	require.Equal(t, initialization.InitializationJob{SandboxID: "box-a", Generation: 7}, initialized)
	require.Equal(t, initialization.VerificationJob{SandboxID: "box-a", Generation: 7}, verified)
}

func TestInitializationWorkersOverrideRiverDefaultTimeout(t *testing.T) {
	initialize := NewInitializeWorker(func(context.Context, initialization.InitializationJob) error { return nil })
	verify := NewVerifyWorker(func(context.Context, initialization.VerificationJob) error { return nil })

	require.Equal(t, 31*time.Minute, initialize.Timeout(nil))
	require.Equal(t, 10*time.Minute, verify.Timeout(nil))
}

func TestInitializationWorkerFinalizesLastAttempt(t *testing.T) {
	finalized := false
	worker := NewInitializeWorker(func(context.Context, initialization.InitializationJob) error { return errors.New("persistent") }).WithFinalizer(func(_ context.Context, job initialization.InitializationJob, cause error) error {
		finalized = true
		require.Equal(t, int64(3), job.Generation)
		require.ErrorContains(t, cause, "persistent")
		return nil
	})
	job := &river.Job[InitializeArgs]{Args: InitializeArgs{SandboxID: "box-a", Generation: 3}, JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.True(t, finalized)
}

func TestInitializationWorkerFinalizesPanicOnLastAttempt(t *testing.T) {
	finalized := false
	worker := NewInitializeWorker(func(context.Context, initialization.InitializationJob) error { panic("super-secret-panic-value") }).WithFinalizer(func(_ context.Context, _ initialization.InitializationJob, cause error) error {
		finalized = true
		require.ErrorContains(t, cause, "initialize worker panic")
		require.NotContains(t, cause.Error(), "super-secret-panic-value")
		return nil
	})
	job := &river.Job[InitializeArgs]{Args: InitializeArgs{SandboxID: "box-a", Generation: 1}, JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.True(t, finalized)
}

func TestInitializationWorkerSnoozesSanitizedFinalizerFailureThenConverges(t *testing.T) {
	finalizeAttempts := 0
	quarantined := false
	worker := NewInitializeWorker(func(context.Context, initialization.InitializationJob) error { return errors.New("persistent") }).WithFinalizer(func(context.Context, initialization.InitializationJob, error) error {
		finalizeAttempts++
		if finalizeAttempts == 1 {
			return errors.New("database secret detail")
		}
		quarantined = true
		return nil
	})
	job := &river.Job[InitializeArgs]{Args: InitializeArgs{SandboxID: "box-a", Generation: 1}, JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}}
	err := worker.Work(context.Background(), job)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.NotContains(t, err.Error(), "secret detail")
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 2, finalizeAttempts)
	require.True(t, quarantined)
}

func TestVerificationWorkerSnoozesFinalizerFailureThenConverges(t *testing.T) {
	attempts := 0
	worker := NewVerifyWorker(func(context.Context, initialization.VerificationJob) error { return errors.New("persistent") }).WithFinalizer(func(context.Context, initialization.VerificationJob, error) error {
		attempts++
		if attempts == 1 {
			return errors.New("database secret detail")
		}
		return nil
	})
	job := &river.Job[VerifyArgs]{Args: VerifyArgs{SandboxID: "box-a", Generation: 1}, JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}}
	err := worker.Work(context.Background(), job)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.NotContains(t, err.Error(), "secret detail")
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 2, attempts)
}

func TestDispatcherRoutesInitializationIntents(t *testing.T) {
	initializePayload, err := json.Marshal(initialization.InitializationJob{SandboxID: "box-a", Generation: 4})
	require.NoError(t, err)
	verifyPayload, err := json.Marshal(initialization.VerificationJob{SandboxID: "box-a", Generation: 4})
	require.NoError(t, err)
	store := &intentStore{intents: []sandbox.JobIntent{
		{Key: "initialize:box-a:4", Type: "initialize_sandbox", Payload: initializePayload, ClaimToken: "one"},
		{Key: "verify:box-a:4", Type: "verify_sandbox", Payload: verifyPayload, ClaimToken: "two"},
	}}
	inserter := &recordingInserter{}

	n, err := NewDispatcher(store, inserter, time.Minute).Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.Equal(t, []InitializeArgs{{SandboxID: "box-a", Generation: 4}}, inserter.initializeArgs)
	require.Equal(t, []VerifyArgs{{SandboxID: "box-a", Generation: 4}}, inserter.verifyArgs)
}

func TestDispatcherRejectsSecretBearingInitializationPayload(t *testing.T) {
	store := &intentStore{intents: []sandbox.JobIntent{{
		Key: "initialize:box-a:4", Type: "initialize_sandbox", ClaimToken: "one",
		Payload: []byte(`{"sandbox_id":"box-a","generation":4,"secret":"must-not-enter-river"}`),
	}}}
	inserter := &recordingInserter{}

	n, err := NewDispatcher(store, inserter, time.Minute).Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Zero(t, n)
	require.Empty(t, inserter.initializeArgs)
	require.Len(t, store.failures, 1)
}
