package competition

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type workflowMemoryStore struct {
	preparation          Preparation
	items                map[string]PreparationItem
	updatePreparationErr error
	listCalls            int
	allocateCalls        int
}

func (s *workflowMemoryStore) GetPreparation(context.Context, string) (Preparation, error) {
	return s.preparation, nil
}
func (s *workflowMemoryStore) UpdatePreparation(_ context.Context, preparation Preparation, expected int64) error {
	if s.updatePreparationErr != nil {
		return s.updatePreparationErr
	}
	if s.preparation.Version != expected || preparation.Version != expected+1 {
		return ErrVersionConflict
	}
	s.preparation = preparation
	return nil
}
func (s *workflowMemoryStore) ListPreparationItems(context.Context, string) ([]PreparationItem, error) {
	s.listCalls++
	out := make([]PreparationItem, 0, len(s.items))
	for _, item := range s.items {
		out = append(out, item)
	}
	return out, nil
}
func (s *workflowMemoryStore) UpdatePreparationItem(_ context.Context, item PreparationItem, expected int64) error {
	current, ok := s.items[item.ID]
	if !ok || current.Version != expected || item.Version != expected+1 {
		return ErrVersionConflict
	}
	s.items[item.ID] = item
	return nil
}

func (s *workflowMemoryStore) AllocatePreparationReplacement(_ context.Context, item PreparationItem, expected int64) (PreparationItem, error) {
	current, ok := s.items[item.ID]
	if !ok || current.Version != expected || current.Stage != StageFailed {
		return PreparationItem{}, ErrVersionConflict
	}
	s.allocateCalls++
	current.Attempt++
	var err error
	current.SandboxID, err = PreparationAttemptSandboxID(s.preparation.ID, current.ID, current.Attempt)
	if err != nil {
		return PreparationItem{}, err
	}
	current.SandboxGeneration = 1
	current.Stage = StageProvisioning
	current.FailureClass = ""
	current.FailureMessage = ""
	current.Version++
	s.items[item.ID] = current
	return current, nil
}

type workflowRunner struct {
	provision, initialize, canary, service, network, retired int
	failStage                                                string
	failOnce                                                 bool
	retryStage                                               string
	cancelStage                                              string
	retireErr                                                error
}

func (r *workflowRunner) Retire(context.Context, PreparationItem) error {
	r.retired++
	return r.retireErr
}

func (r *workflowRunner) maybeFail(stage string) error {
	if r.cancelStage == stage {
		return fmt.Errorf("%s aborted: %w", stage, context.Canceled)
	}
	if r.retryStage == stage {
		return &sandbox.RetryAfterError{After: time.Second, Cause: errors.New(stage + " dependency unavailable")}
	}
	if r.failStage == stage {
		if r.failOnce {
			r.failStage = ""
		}
		return errors.New(stage + " failed")
	}
	return nil
}
func (r *workflowRunner) Provision(_ context.Context, item PreparationItem) (string, int64, error) {
	r.provision++
	if err := r.maybeFail("provision"); err != nil {
		return "", 0, err
	}
	return item.SandboxID, item.SandboxGeneration, nil
}
func (r *workflowRunner) Initialize(context.Context, PreparationItem) error {
	r.initialize++
	return r.maybeFail("initialize")
}
func (r *workflowRunner) VerifyCanary(context.Context, PreparationItem) error {
	r.canary++
	return r.maybeFail("canary")
}
func (r *workflowRunner) VerifyServices(context.Context, PreparationItem) error {
	r.service++
	return r.maybeFail("service")
}
func (r *workflowRunner) VerifyNetwork(context.Context, PreparationItem) error {
	r.network++
	return r.maybeFail("network")
}

func newWorkflowFixture(t *testing.T) (*workflowMemoryStore, *workflowRunner, *PreparationWorkflow) {
	t.Helper()
	now := time.Date(2026, time.August, 18, 1, 0, 0, 0, time.UTC)
	p, err := NewPreparation("prep-1", "competition-1", 1, 4, "preflight-1", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Minute)))
	store := &workflowMemoryStore{preparation: p, items: make(map[string]PreparationItem)}
	for n, pair := range [][2]string{{"team-a", "challenge-a"}, {"team-a", "challenge-b"}, {"team-b", "challenge-a"}, {"team-b", "challenge-b"}} {
		itemID := fmt.Sprintf("item-%d", n+1)
		sandboxID, sandboxErr := PreparationAttemptSandboxID(p.ID, itemID, 1)
		require.NoError(t, sandboxErr)
		item, itemErr := NewPreparationItem(p.ID, p.CompetitionID, p.FrozenVersion, pair[0], pair[1], sandboxID, 1, now)
		require.NoError(t, itemErr)
		item.ID = itemID
		item.SandboxID = sandboxID
		item.Attempt = 1
		item.Stage = StageProvisioning
		store.items[item.ID] = item
	}
	runner := &workflowRunner{}
	w := &PreparationWorkflow{Store: store, Runner: runner, Now: func() time.Time { return now.Add(2 * time.Minute) }}
	return store, runner, w
}

// A dependency that never recovers must land a terminal failure. The durable
// adapter snoozes a RetryAfterError, and River's snooze decrements the attempt
// counter, so no retry budget can ever expire: the stage deadline is the only
// thing that ends the loop.
func TestPreparationWorkflowFailsItemAfterStageDeadline(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	workflow.StageTimeout = 30 * time.Minute
	runner.retryStage = "service"

	// First pass parks the item in `verifying` and records the stage entry time.
	err := workflow.RunItem(context.Background(), store.preparation.ID, "item-1")
	require.ErrorIs(t, err, sandbox.ErrRetry)
	require.Equal(t, StageVerifying, store.items["item-1"].Stage)
	require.Empty(t, store.items["item-1"].FailureMessage)

	entered := store.items["item-1"].UpdatedAt

	// A redelivery still inside the deadline keeps asking to be retried.
	workflow.Now = func() time.Time { return entered.Add(20 * time.Minute) }
	err = workflow.RunItem(context.Background(), store.preparation.ID, "item-1")
	require.ErrorIs(t, err, sandbox.ErrRetry)
	require.Equal(t, StageVerifying, store.items["item-1"].Stage)
	require.Equal(t, entered, store.items["item-1"].UpdatedAt, "retrying a stage must not advance its entry time")

	// Past the deadline the item becomes terminal, with a diagnosable reason.
	workflow.Now = func() time.Time { return entered.Add(31 * time.Minute) }
	err = workflow.RunItem(context.Background(), store.preparation.ID, "item-1")
	require.Error(t, err)
	failed := store.items["item-1"]
	require.Equal(t, StageFailed, failed.Stage)
	require.Equal(t, "service_timeout", failed.FailureClass)
	require.Contains(t, failed.FailureMessage, "service dependency unavailable")
	require.Contains(t, failed.FailureMessage, "30m0s")
}

// A cancelled context means this worker is shutting down, not that the item is
// unhealthy. It must keep its stage and must not consume the stage deadline,
// otherwise a rolling restart marks healthy items failed.
func TestPreparationWorkflowKeepsStageWhenContextIsCancelled(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	entered := store.items["item-1"].UpdatedAt
	workflow.StageTimeout = 30 * time.Minute
	runner.cancelStage = "service"
	workflow.Now = func() time.Time { return entered.Add(90 * time.Minute) }

	err := workflow.RunItem(context.Background(), store.preparation.ID, "item-1")
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, StageVerifying, store.items["item-1"].Stage)
	require.Empty(t, store.items["item-1"].FailureClass)
	require.Empty(t, store.items["item-1"].FailureMessage)
}

func TestPreparationWorkflowCompletesFourItemsAndReadyReplayIsIdempotent(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	for id := range store.items {
		require.NoError(t, workflow.RunItem(context.Background(), store.preparation.ID, id))
	}
	require.Equal(t, 4, runner.provision)
	require.Equal(t, 4, runner.initialize)
	require.Equal(t, 4, runner.canary)
	require.Equal(t, 4, runner.service)
	require.Equal(t, 4, runner.network)
	for id, item := range store.items {
		require.Equal(t, StageReady, item.Stage, id)
		require.NoError(t, workflow.RunItem(context.Background(), store.preparation.ID, id))
	}
	require.Equal(t, 4, runner.provision)
	require.Equal(t, 4, runner.network)
}

func TestPreparationWorkflowResumesPendingPreparation(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	store.preparation.State = PreparationPending
	store.preparation.Version = 1

	require.NoError(t, workflow.RunItem(context.Background(), store.preparation.ID, "item-1"))
	require.Equal(t, PreparationRunning, store.preparation.State)
	require.Equal(t, int64(2), store.preparation.Version)
	require.Equal(t, 1, runner.provision)
	require.Equal(t, StageReady, store.items["item-1"].Stage)
}

func TestPreparationWorkflowPendingRepairConflictHasNoSideEffects(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	store.preparation.State = PreparationPending
	store.preparation.Version = 1
	store.updatePreparationErr = ErrVersionConflict
	readyCalls := 0
	workflow.OnItemReady = func(context.Context, string) error {
		readyCalls++
		return nil
	}

	err := workflow.RunItem(context.Background(), store.preparation.ID, "item-1")
	require.ErrorIs(t, err, ErrVersionConflict)
	require.Equal(t, 0, store.listCalls)
	require.Equal(t, 0, runner.provision)
	require.Equal(t, 0, readyCalls)
}

func TestPreparationWorkflowFailureAndReplacementOnlyTouchOneItem(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	runner.failStage, runner.failOnce = "service", true
	failedID := "item-1"
	require.Error(t, workflow.RunItem(context.Background(), store.preparation.ID, failedID))
	require.Equal(t, StageFailed, store.items[failedID].Stage)
	for id := range store.items {
		if id != failedID {
			require.NoError(t, workflow.RunItem(context.Background(), store.preparation.ID, id))
		}
	}
	before := runner.provision
	oldSandboxID := store.items[failedID].SandboxID
	require.NoError(t, workflow.ReplaceItem(context.Background(), store.preparation.ID, failedID))
	require.Equal(t, 1, store.allocateCalls)
	require.NotEqual(t, oldSandboxID, store.items[failedID].SandboxID)
	require.NoError(t, workflow.RunItem(context.Background(), store.preparation.ID, failedID))
	require.Equal(t, before+1, runner.provision)
	require.Equal(t, 1, runner.retired)
	require.Equal(t, StageReady, store.items[failedID].Stage)
	require.Equal(t, 2, store.items[failedID].Attempt)
	// A duplicate replacement delivery after the successful attempt is an
	// acknowledged no-op, not a third attempt.
	require.NoError(t, workflow.ReplaceItem(context.Background(), store.preparation.ID, failedID))
	require.Equal(t, 2, store.items[failedID].Attempt)
	for id, item := range store.items {
		if id != failedID {
			require.Equal(t, 1, item.Attempt, id)
		}
	}
}

func TestPreparationReplacementWaitsForOldSandboxCleanupBeforeAllocation(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	failedID := "item-1"
	item := store.items[failedID]
	item.Stage = StageFailed
	item.FailureClass = "service"
	item.Version++
	store.items[failedID] = item
	runner.retireErr = &sandbox.RetryAfterError{After: time.Second, Cause: errors.New("destroying")}

	err := workflow.ReplaceItem(context.Background(), store.preparation.ID, failedID)
	require.Error(t, err)
	require.Zero(t, store.allocateCalls)
	require.Equal(t, item.SandboxID, store.items[failedID].SandboxID)
	require.Equal(t, item.Attempt, store.items[failedID].Attempt)

	runner.retireErr = nil
	require.NoError(t, workflow.ReplaceItem(context.Background(), store.preparation.ID, failedID))
	require.Equal(t, 1, store.allocateCalls)
	require.NotEqual(t, item.SandboxID, store.items[failedID].SandboxID)
}

func TestPreparationWorkflowRejectsUnallocatedItemBeforeRunnerSideEffect(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	item := store.items["item-1"]
	item.SandboxID = ""
	item.SandboxGeneration = 0
	item.Attempt = 0
	item.Stage = StagePending
	store.items[item.ID] = item

	err := workflow.RunItem(context.Background(), store.preparation.ID, item.ID)
	require.ErrorIs(t, err, ErrInvalidPreparationItem)
	require.Zero(t, runner.provision)
}

func TestPreparationWorkflowResumesFromPersistedStageAfterRestart(t *testing.T) {
	store, runner, workflow := newWorkflowFixture(t)
	id := "item-1"
	item := store.items[id]
	item.Stage = StageInitializing
	item.SandboxID = "sandbox-recovered"
	item.SandboxGeneration = 7
	item.Attempt = 1
	item.Version++
	store.items[id] = item

	// A fresh workflow instance represents a new process after River redelivery.
	fresh := &PreparationWorkflow{Store: store, Runner: runner, Now: workflow.Now}
	require.NoError(t, fresh.RunItem(context.Background(), store.preparation.ID, id))
	require.Equal(t, 0, runner.provision)
	require.Equal(t, 1, runner.initialize)
	require.Equal(t, StageReady, store.items[id].Stage)
}
