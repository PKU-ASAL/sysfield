package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/workflow"
	"github.com/stretchr/testify/require"
)

func TestProvisionArgsAreUniqueBySandboxAndGeneration(t *testing.T) {
	args := ProvisionArgs{SandboxID: "box-a", Generation: 2}
	opts := args.InsertOpts()
	require.True(t, opts.UniqueOpts.ByArgs)
	require.Equal(t, "provision_sandbox", args.Kind())
	require.Equal(t, 25, opts.MaxAttempts)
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
	intents []core.JobIntent
	acks    []string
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
