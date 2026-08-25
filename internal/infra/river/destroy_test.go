package river

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
)

func TestDestroyWorkerTreatsRedeliveredTerminalJobAsComplete(t *testing.T) {
	worker := NewDestroyWorker(func(context.Context, sandbox.DestroyJob) error { return sandbox.ErrDiscard })

	err := worker.Work(context.Background(), riverDestroyJob(DestroyArgs{SandboxID: "box", Generation: 2, LeaseGeneration: 1}))

	require.NoError(t, err)
}

func TestDestroyWorkerSnoozesConvergentRetry(t *testing.T) {
	worker := NewDestroyWorker(func(context.Context, sandbox.DestroyJob) error {
		return &sandbox.RetryAfterError{After: 3 * time.Second, Cause: errors.New("provider operation running")}
	})

	err := worker.Work(context.Background(), riverDestroyJob(DestroyArgs{SandboxID: "box", Generation: 2, LeaseGeneration: 1}))

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.Equal(t, 3*time.Second, snooze.Duration)
}

func TestDestroyWorkerImmediatelyFinalizesConfirmedProviderFailure(t *testing.T) {
	job := riverDestroyJob(DestroyArgs{SandboxID: "box", Generation: 2, LeaseGeneration: 1})
	var finalized sandbox.DestroyJob
	var cause error
	worker := NewDestroyWorker(func(context.Context, sandbox.DestroyJob) error {
		return &sandbox.TerminalDestroyError{Cause: errors.New("provider cleanup failed")}
	}).WithFinalizer(func(_ context.Context, got sandbox.DestroyJob, gotCause error) error {
		finalized, cause = got, gotCause
		return nil
	})

	err := worker.Work(context.Background(), job)

	require.NoError(t, err)
	require.Equal(t, sandbox.DestroyJob{SandboxID: "box", Generation: 2, LeaseGeneration: 1}, finalized)
	require.ErrorContains(t, cause, "provider cleanup failed")
}

func riverDestroyJob(args DestroyArgs) *river.Job[DestroyArgs] {
	return &river.Job[DestroyArgs]{Args: args}
}
