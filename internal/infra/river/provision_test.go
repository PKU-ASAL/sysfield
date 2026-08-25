package river

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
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

func TestProvisionWorkerFinalAttemptRetriesUntilFinalizationPersists(t *testing.T) {
	finalizeAttempts := 0
	w := NewProvisionWorker(func(context.Context, sandbox.ProvisionJob) error { return errors.New("persistent") }).WithFinalizer(func(context.Context, sandbox.ProvisionJob, error) error {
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

func TestProvisionWorkerFinalizesPanicWithoutRecoveredValue(t *testing.T) {
	var cause error
	worker := NewProvisionWorker(func(context.Context, sandbox.ProvisionJob) error { panic("super-secret-panic-value") }).WithFinalizer(func(_ context.Context, _ sandbox.ProvisionJob, err error) error { cause = err; return nil })
	job := &river.Job[ProvisionArgs]{JobRow: &rivertype.JobRow{Attempt: 3, MaxAttempts: 3}, Args: ProvisionArgs{SandboxID: "box-a", Generation: 1}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.EqualError(t, cause, "provision worker panic")
	require.NotContains(t, cause.Error(), "super-secret-panic-value")
}

func TestDispatcherInsertsThenAcknowledgesClaim(t *testing.T) {
	payload, _ := json.Marshal(sandbox.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []sandbox.JobIntent{{Key: "provision:box-a:1", Type: "provision_sandbox", Payload: payload, ClaimToken: "owner-a"}}}
	inserter := &recordingInserter{}
	dispatcher := NewDispatcher(store, inserter, time.Minute)
	n, err := dispatcher.Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"provision:box-a:1:owner-a"}, store.acks)
	require.Equal(t, []ProvisionArgs{{SandboxID: "box-a", Generation: 1}}, inserter.args)
}

func TestDispatcherRoutesCompetitionPreparationIntent(t *testing.T) {
	payload, _ := json.Marshal(PrepareCompetitionArgs{CompetitionID: "trial", PreparationID: "prep-trial-1", ItemID: "trial-v1:team-a:challenge-a", Attempt: 2})
	store := &intentStore{intents: []sandbox.JobIntent{{Key: "competition_prepare:item", Type: "prepare_competition_item", Payload: payload, ClaimToken: "owner"}}}
	inserter := &recordingInserter{}
	n, err := NewDispatcher(store, inserter, time.Minute).Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []PrepareCompetitionArgs{{CompetitionID: "trial", PreparationID: "prep-trial-1", ItemID: "trial-v1:team-a:challenge-a", Attempt: 2}}, inserter.competitionArgs)
	require.Equal(t, []string{"competition_prepare:item:owner"}, store.acks)
}

func TestDispatcherRoutesCompetitionAbortIntent(t *testing.T) {
	payload, _ := json.Marshal(AbortCompetitionArgs{CompetitionID: "trial", PreparationID: "prep-trial", OperationID: "abort:prep-trial", OperationVersion: 2})
	store := &intentStore{intents: []sandbox.JobIntent{{Key: "competition_abort:prep-trial", Type: "abort_competition_preparation", Payload: payload, ClaimToken: "owner"}}}
	inserter := &recordingInserter{}
	n, err := NewDispatcher(store, inserter, time.Minute).Dispatch(context.Background(), 10)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []AbortCompetitionArgs{{CompetitionID: "trial", PreparationID: "prep-trial", OperationID: "abort:prep-trial", OperationVersion: 2}}, inserter.abortArgs)
	require.Equal(t, []string{"competition_abort:prep-trial:owner"}, store.acks)
}

func TestDispatcherDoesNotAcknowledgeFailedInsert(t *testing.T) {
	payload, _ := json.Marshal(sandbox.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []sandbox.JobIntent{{Key: "k", Type: "provision_sandbox", Payload: payload, ClaimToken: "owner"}}}
	dispatcher := NewDispatcher(store, &recordingInserter{err: errors.New("db unavailable")}, time.Minute)
	_, err := dispatcher.Dispatch(context.Background(), 10)
	require.Error(t, err)
	require.Empty(t, store.acks)
}

func TestDispatcherDeadLettersPoisonAndContinuesBatch(t *testing.T) {
	valid, _ := json.Marshal(sandbox.ProvisionJob{SandboxID: "box-a", Generation: 1})
	store := &intentStore{intents: []sandbox.JobIntent{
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
	worker := NewProvisionWorker(func(context.Context, sandbox.ProvisionJob) error {
		return &sandbox.RetryAfterError{After: 3 * time.Second, Cause: errors.New("pending")}
	})
	err := worker.run(context.Background(), ProvisionArgs{SandboxID: "box-a", Generation: 1})
	var snooze interface{ Error() string }
	require.Error(t, err)
	require.ErrorAs(t, err, &snooze)

	worker = NewProvisionWorker(func(context.Context, sandbox.ProvisionJob) error { return sandbox.ErrDiscard })
	require.NoError(t, worker.run(context.Background(), ProvisionArgs{SandboxID: "box-a", Generation: 1}))
}

type intentStore struct {
	intents  []sandbox.JobIntent
	acks     []string
	failures []string
}

func (s *intentStore) MarkJobIntentFailed(_ context.Context, key, token, reason string) error {
	s.failures = append(s.failures, key+":"+token+":"+reason)
	return nil
}

func (s *intentStore) ClaimJobIntents(context.Context, int, time.Duration) ([]sandbox.JobIntent, error) {
	return s.intents, nil
}
func (s *intentStore) MarkJobIntentDispatched(_ context.Context, key, token string) error {
	s.acks = append(s.acks, key+":"+token)
	return nil
}

type recordingInserter struct {
	args            []ProvisionArgs
	initializeArgs  []InitializeArgs
	verifyArgs      []VerifyArgs
	competitionArgs []PrepareCompetitionArgs
	replacementArgs []ReplaceCompetitionArgs
	abortArgs       []AbortCompetitionArgs
	err             error
}

func (i *recordingInserter) EnqueuePreparationAbort(_ context.Context, competitionID, preparationID, operationID string, operationVersion int64) error {
	i.abortArgs = append(i.abortArgs, AbortCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, OperationID: operationID, OperationVersion: operationVersion})
	return i.err
}

func (i *recordingInserter) EnqueuePreparationItem(_ context.Context, competitionID, preparationID, itemID string, attempt int, lane competition.PreparationLane) error {
	i.competitionArgs = append(i.competitionArgs, PrepareCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, ItemID: itemID, Attempt: attempt, Lane: lane})
	return i.err
}
func (i *recordingInserter) EnqueuePreparationReplacement(_ context.Context, competitionID, preparationID, itemID string, attempt int) error {
	i.replacementArgs = append(i.replacementArgs, ReplaceCompetitionArgs{CompetitionID: competitionID, PreparationID: preparationID, ItemID: itemID, Attempt: attempt})
	return i.err
}

func (i *recordingInserter) InsertProvision(_ context.Context, args ProvisionArgs) error {
	i.args = append(i.args, args)
	return i.err
}

func (i *recordingInserter) InsertInitialize(_ context.Context, args InitializeArgs) error {
	i.initializeArgs = append(i.initializeArgs, args)
	return i.err
}

func (i *recordingInserter) InsertVerify(_ context.Context, args VerifyArgs) error {
	i.verifyArgs = append(i.verifyArgs, args)
	return i.err
}
