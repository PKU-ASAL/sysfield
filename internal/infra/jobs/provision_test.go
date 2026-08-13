package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/workflow"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

func TestProvisionArgsAreUniqueBySandboxAndGeneration(t *testing.T) {
	args := ProvisionArgs{SandboxID: "box-a", Generation: 2}
	opts := args.InsertOpts()
	require.True(t, opts.UniqueOpts.ByArgs)
	require.Equal(t, "provision_sandbox", args.Kind())
	require.Equal(t, 25, opts.MaxAttempts)
}

func TestTerminalErrorHandlerFinalizesOnlyExhaustedProvisionJob(t *testing.T) {
	var finalized []FinalizeProvisionFailureArgs
	h := NewTerminalErrorHandler(func(_ context.Context, job FinalizeProvisionFailureArgs) error {
		finalized = append(finalized, job)
		return nil
	})
	encoded, _ := json.Marshal(ProvisionArgs{SandboxID: "box-a", Generation: 1})
	row := &rivertype.JobRow{Kind: "provision_sandbox", EncodedArgs: encoded, Attempt: 2, MaxAttempts: 3}
	h.HandleError(context.Background(), row, errors.New("persistent"))
	require.Empty(t, finalized)
	row.Attempt = 3
	h.HandleError(context.Background(), row, errors.New("persistent"))
	require.Equal(t, []FinalizeProvisionFailureArgs{{SandboxID: "box-a", Generation: 1, Reason: "persistent"}}, finalized)
}

func TestFinalizeWorkerRetriesTransientFailureThenConverges(t *testing.T) {
	attempts := 0
	w := NewFinalizeWorker(func(context.Context, core.ProvisionJob, error) error {
		attempts++
		if attempts == 1 {
			return core.ErrProviderTransient
		}
		return nil
	})
	job := &river.Job[FinalizeProvisionFailureArgs]{Args: FinalizeProvisionFailureArgs{SandboxID: "box-a", Generation: 1, Reason: "failed"}}
	require.Error(t, w.Work(context.Background(), job))
	require.NoError(t, w.Work(context.Background(), job))
	require.Equal(t, 2, attempts)
}

func TestProvisionWorkerFinalAttemptRetriesUntilFinalizationPersists(t *testing.T) {
	finalizeAttempts := 0
	w := NewProvisionWorker(func(context.Context, core.ProvisionJob) error { return errors.New("persistent") }).WithFinalizer(func(context.Context, core.ProvisionJob, error) error {
		finalizeAttempts++
		if finalizeAttempts == 1 {
			return errors.New("db transient")
		}
		return nil
	})
	job := &river.Job[ProvisionArgs]{JobRow: &rivertype.JobRow{Attempt: 3, MaxAttempts: 3}, Args: ProvisionArgs{SandboxID: "box-a", Generation: 1}}
	require.Error(t, w.Work(context.Background(), job))
	job.Attempt = 4
	require.NoError(t, w.Work(context.Background(), job))
	require.Equal(t, 2, finalizeAttempts)
}

func TestProvisionWorkerFinalizesPanicOnLastAttempt(t *testing.T) {
	var cause error
	worker := NewProvisionWorker(func(context.Context, core.ProvisionJob) error { panic("boom") }).WithFinalizer(func(_ context.Context, _ core.ProvisionJob, err error) error { cause = err; return nil })
	job := &river.Job[ProvisionArgs]{JobRow: &rivertype.JobRow{Attempt: 3, MaxAttempts: 3}, Args: ProvisionArgs{SandboxID: "box-a", Generation: 1}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.ErrorContains(t, cause, "panic: boom")
}

func TestDispatcherInsertsThenAcknowledgesClaim(t *testing.T) {
	payload, _ := json.Marshal(core.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []core.JobIntent{{Key: "provision:box-a:1", Type: "provision_sandbox", Payload: payload, ClaimToken: "owner-a"}}}
	inserter := &recordingInserter{}
	dispatcher := NewDispatcher(store, inserter, time.Minute)
	n, err := dispatcher.Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"provision:box-a:1:owner-a"}, store.acks)
	require.Equal(t, []ProvisionArgs{{SandboxID: "box-a", Generation: 1}}, inserter.args)
}

func TestDispatcherDoesNotAcknowledgeFailedInsert(t *testing.T) {
	payload, _ := json.Marshal(core.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []core.JobIntent{{Key: "k", Type: "provision_sandbox", Payload: payload, ClaimToken: "owner"}}}
	dispatcher := NewDispatcher(store, &recordingInserter{err: errors.New("db unavailable")}, time.Minute)
	_, err := dispatcher.Dispatch(context.Background(), 10)
	require.Error(t, err)
	require.Empty(t, store.acks)
}

func TestDispatcherDeadLettersPoisonAndContinuesBatch(t *testing.T) {
	valid, _ := json.Marshal(core.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []core.JobIntent{
		{Key: "bad-type", Type: "unknown", Payload: []byte(`{}`), ClaimToken: "a"},
		{Key: "bad-json", Type: "provision_sandbox", Payload: []byte(`{`), ClaimToken: "b"},
		{Key: "valid", Type: "provision_sandbox", Payload: valid, ClaimToken: "c"},
	}}
	inserter := &recordingInserter{}
	n, err := NewDispatcher(store, inserter, time.Minute).Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Len(t, store.failures, 2)
	require.Equal(t, []string{"valid:c"}, store.acks)
}

func TestWorkerMapsRetryAndDiscard(t *testing.T) {
	worker := NewProvisionWorker(func(context.Context, core.ProvisionJob) error {
		return &workflow.RetryAfterError{After: 3 * time.Second, Cause: errors.New("pending")}
	})
	err := worker.run(context.Background(), ProvisionArgs{SandboxID: "box-a", Generation: 1})
	var snooze interface{ Error() string }
	require.Error(t, err)
	require.ErrorAs(t, err, &snooze)

	worker = NewProvisionWorker(func(context.Context, core.ProvisionJob) error { return workflow.ErrDiscard })
	require.NoError(t, worker.run(context.Background(), ProvisionArgs{SandboxID: "box-a", Generation: 1}))
}

type intentStore struct {
	intents  []core.JobIntent
	acks     []string
	failures []string
}

func (s *intentStore) MarkJobIntentFailed(_ context.Context, key, token, reason string) error {
	s.failures = append(s.failures, key+":"+token+":"+reason)
	return nil
}

func (s *intentStore) ClaimJobIntents(context.Context, int, time.Duration) ([]core.JobIntent, error) {
	return s.intents, nil
}
func (s *intentStore) MarkJobIntentDispatched(_ context.Context, key, token string) error {
	s.acks = append(s.acks, key+":"+token)
	return nil
}

type recordingInserter struct {
	args []ProvisionArgs
	err  error
}

func (i *recordingInserter) InsertProvision(_ context.Context, args ProvisionArgs) error {
	i.args = append(i.args, args)
	return i.err
}
