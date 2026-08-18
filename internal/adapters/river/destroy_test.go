package river

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/sandbox"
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

func riverDestroyJob(args DestroyArgs) *river.Job[DestroyArgs] {
	return &river.Job[DestroyArgs]{Args: args}
}
