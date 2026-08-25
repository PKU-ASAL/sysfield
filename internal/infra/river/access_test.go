package river

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

func TestAccessApplyWorkerFinalizesLastAttempt(t *testing.T) {
	var finalized access.AccessJob
	worker := (&AccessApplyWorker{Handle: func(context.Context, access.AccessJob) error {
		return errors.New("persistent")
	}}).WithFinalizer(func(_ context.Context, job access.AccessJob, _ error) error {
		finalized = job
		return nil
	})
	job := &river.Job[AccessApplyArgs]{JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}, Args: AccessApplyArgs{LeaseID: "lease-a", SandboxID: "sandbox-a", Generation: 2}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, access.AccessJob{LeaseID: "lease-a", SandboxID: "sandbox-a", Generation: 2}, finalized)
}

func TestAccessRevokeWorkerSnoozesWhenFinalizerFails(t *testing.T) {
	worker := (&AccessRevokeWorker{Handle: func(context.Context, access.AccessJob) error {
		return errors.New("persistent")
	}}).WithFinalizer(func(context.Context, access.AccessJob, error) error {
		return errors.New("database unavailable")
	})
	job := &river.Job[AccessRevokeArgs]{JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}, Args: AccessRevokeArgs{LeaseID: "lease-a"}}

	err := worker.Work(context.Background(), job)
	require.Error(t, err)
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.Equal(t, 64*time.Second, snooze.Duration)
}

func TestAccessRevokeWorkerNeverCompletesPersistentHelperFailureAtMaxAttempts(t *testing.T) {
	worker := (&AccessRevokeWorker{Handle: func(context.Context, access.AccessJob) error {
		return errors.New("helper cleanup failed")
	}}).WithFinalizer(func(context.Context, access.AccessJob, error) error {
		return errors.New("cleanup remains unconfirmed")
	})
	job := &river.Job[AccessRevokeArgs]{JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}, Args: AccessRevokeArgs{LeaseID: "lease-revoked"}}

	err := worker.Work(context.Background(), job)

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
}

func TestAccessWorkerFinalizesPanicOnLastAttempt(t *testing.T) {
	called := false
	worker := (&AccessApplyWorker{Handle: func(context.Context, access.AccessJob) error {
		panic("private runtime detail")
	}}).WithFinalizer(func(_ context.Context, _ access.AccessJob, cause error) error {
		called = true
		require.EqualError(t, cause, "access apply worker panic")
		return nil
	})
	job := &river.Job[AccessApplyArgs]{JobRow: &rivertype.JobRow{Attempt: 25, MaxAttempts: 25}, Args: AccessApplyArgs{LeaseID: "lease-a"}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.True(t, called)
}
