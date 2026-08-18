package river

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/require"
)

func TestCompetitionPreparationJobsUseStableIdentityAndUniqueArgs(t *testing.T) {
	args := PrepareCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", ItemID: "item-a", Attempt: 2}
	require.Equal(t, "prepare_competition_item", args.Kind())
	require.True(t, args.InsertOpts().UniqueOpts.ByArgs)
	replace := ReplaceCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", ItemID: "item-a", Attempt: 2}
	require.Equal(t, "replace_competition_item", replace.Kind())
	require.True(t, replace.InsertOpts().UniqueOpts.ByArgs)
}

func TestCompetitionItemWorkerReloadsIdentityAfterRestart(t *testing.T) {
	var got PrepareCompetitionArgs
	worker := NewCompetitionItemWorker(func(_ context.Context, args PrepareCompetitionArgs) error { got = args; return nil })
	job := &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1}, got)
}

type workflowWorkerStore struct {
	p             competition.Preparation
	items         map[string]competition.PreparationItem
	afterAllocate func(*workflowWorkerStore)
	legacyAttempt int
}

func (s *workflowWorkerStore) ResolvePreparationAttemptAt(context.Context, string, time.Time) (int, error) {
	return s.legacyAttempt, nil
}

func (s *workflowWorkerStore) GetPreparation(context.Context, string) (competition.Preparation, error) {
	return s.p, nil
}
func (s *workflowWorkerStore) UpdatePreparation(_ context.Context, preparation competition.Preparation, expected int64) error {
	if s.p.Version != expected || preparation.Version != expected+1 {
		return fmt.Errorf("version conflict")
	}
	s.p = preparation
	return nil
}
func (s *workflowWorkerStore) ListPreparationItems(context.Context, string) ([]competition.PreparationItem, error) {
	items := make([]competition.PreparationItem, 0, len(s.items))
	for _, item := range s.items {
		items = append(items, item)
	}
	return items, nil
}
func (s *workflowWorkerStore) UpdatePreparationItem(_ context.Context, item competition.PreparationItem, expected int64) error {
	current := s.items[item.ID]
	if current.Version != expected {
		return fmt.Errorf("version conflict")
	}
	s.items[item.ID] = item
	return nil
}
func (s *workflowWorkerStore) AllocatePreparationReplacement(_ context.Context, item competition.PreparationItem, expected int64) (competition.PreparationItem, error) {
	current := s.items[item.ID]
	if current.Version != expected || current.Stage != competition.StageFailed {
		return competition.PreparationItem{}, fmt.Errorf("version conflict")
	}
	current.Attempt++
	current.SandboxID = fmt.Sprintf("sandbox-attempt-%d", current.Attempt)
	current.SandboxGeneration = 1
	current.Stage = competition.StageProvisioning
	current.Version++
	s.items[item.ID] = current
	if s.afterAllocate != nil {
		s.afterAllocate(s)
	}
	return current, nil
}

type workflowWorkerRunner struct{ calls int }

func (r *workflowWorkerRunner) Retire(context.Context, competition.PreparationItem) error {
	return nil
}

func (r *workflowWorkerRunner) Provision(_ context.Context, item competition.PreparationItem) (string, int64, error) {
	r.calls++
	return item.SandboxID, item.SandboxGeneration, nil
}
func (r *workflowWorkerRunner) Initialize(context.Context, competition.PreparationItem) error {
	return nil
}
func (r *workflowWorkerRunner) VerifyCanary(context.Context, competition.PreparationItem) error {
	return nil
}
func (r *workflowWorkerRunner) VerifyServices(context.Context, competition.PreparationItem) error {
	return nil
}
func (r *workflowWorkerRunner) VerifyNetwork(context.Context, competition.PreparationItem) error {
	return nil
}

func TestPreparationWorkflowWorkerActuallyRunsPersistedWorkflow(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch", SandboxID: "sandbox-worker", SandboxGeneration: 1, Stage: competition.StageProvisioning, Attempt: 1, Version: 1, CreatedAt: now, UpdatedAt: now}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}}
	runner := &workflowWorkerRunner{}
	workflow := &competition.PreparationWorkflow{Store: store, Runner: runner, Now: func() time.Time { return now.Add(2 * time.Second) }}
	worker := NewPreparationWorkflowWorker(workflow)
	job := &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 1, runner.calls)
	require.Equal(t, competition.StageReady, store.items["i"].Stage)
}

func TestPreparationWorkflowWorkerAcknowledgesDurableFailure(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch", Stage: competition.StageFailed, FailureClass: "service", FailureMessage: "unhealthy", Attempt: 1, Version: 1, CreatedAt: now, UpdatedAt: now}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}}
	runner := &workflowWorkerRunner{}
	workflow := &competition.PreparationWorkflow{Store: store, Runner: runner}
	worker := NewPreparationWorkflowWorker(workflow)
	job := &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 0, runner.calls)
}

func TestPreparationWorkflowWorkerAcknowledgesStaleAttemptWithoutAdvancingReplacement(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch", SandboxID: "sandbox-attempt-2", SandboxGeneration: 1, Stage: competition.StageProvisioning, Attempt: 2, Version: 3, CreatedAt: now, UpdatedAt: now}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}}
	runner := &workflowWorkerRunner{}
	worker := NewPreparationWorkflowWorker(&competition.PreparationWorkflow{Store: store, Runner: runner})

	require.NoError(t, worker.Work(context.Background(), &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1}}))
	require.Zero(t, runner.calls)
	require.Equal(t, competition.StageProvisioning, store.items["i"].Stage)
}

func TestPreparationWorkflowWorkerRunsLegacyJobAtOriginalAttempt(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch", SandboxID: "sandbox-attempt-1", SandboxGeneration: 1, Stage: competition.StageProvisioning, Attempt: 1, Version: 1, CreatedAt: now, UpdatedAt: now}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}, legacyAttempt: 1}
	runner := &workflowWorkerRunner{}
	worker := NewPreparationWorkflowWorker(&competition.PreparationWorkflow{Store: store, Runner: runner})
	job := &river.Job[PrepareCompetitionArgs]{JobRow: &rivertype.JobRow{CreatedAt: now.Add(2 * time.Second)}, Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i"}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 1, runner.calls)
}

func TestPreparationWorkflowWorkerAcknowledgesLegacyJobFromSupersededAttempt(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch", SandboxID: "sandbox-attempt-2", SandboxGeneration: 1, Stage: competition.StageProvisioning, Attempt: 2, Version: 3, CreatedAt: now, UpdatedAt: now}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}, legacyAttempt: 1}
	runner := &workflowWorkerRunner{}
	worker := NewPreparationWorkflowWorker(&competition.PreparationWorkflow{Store: store, Runner: runner})
	job := &river.Job[PrepareCompetitionArgs]{JobRow: &rivertype.JobRow{CreatedAt: now.Add(2 * time.Second)}, Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i"}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.Zero(t, runner.calls)
	require.Equal(t, 2, store.items["i"].Attempt)
}

func TestPreparationReplacementWorkerDoesNotAllocatePastMessageAttemptAfterTerminalFailure(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{
		ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch",
		SandboxID: "sandbox-attempt-2", SandboxGeneration: 1,
		Stage: competition.StageFailed, FailureClass: "service", FailureMessage: "unhealthy",
		Attempt: 2, Version: 3, CreatedAt: now, UpdatedAt: now,
	}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}}
	workflow := &competition.PreparationWorkflow{Store: store, Runner: &workflowWorkerRunner{}}
	worker := NewPreparationReplacementWorker(workflow)
	job := &river.Job[ReplaceCompetitionArgs]{Args: ReplaceCompetitionArgs{
		CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 2,
	}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, 2, store.items["i"].Attempt)
	require.Equal(t, competition.StageFailed, store.items["i"].Stage)
}

func TestPreparationReplacementWorkerDoesNotRunAttemptAdvancedConcurrently(t *testing.T) {
	now := time.Now().UTC()
	p, err := competition.NewPreparation("p", "c", 1, 1, "preflight", now)
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(time.Second)))
	item := competition.PreparationItem{
		ID: "i", PreparationID: p.ID, TeamID: "t", ChallengeID: "ch",
		SandboxID: "sandbox-attempt-1", SandboxGeneration: 1,
		Stage: competition.StageFailed, FailureClass: "service", FailureMessage: "unhealthy",
		Attempt: 1, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	store := &workflowWorkerStore{p: p, items: map[string]competition.PreparationItem{"i": item}}
	store.afterAllocate = func(store *workflowWorkerStore) {
		advanced := store.items["i"]
		advanced.Attempt = 3
		advanced.SandboxID = "sandbox-attempt-3"
		advanced.Version++
		store.items["i"] = advanced
	}
	runner := &workflowWorkerRunner{}
	worker := NewPreparationReplacementWorker(&competition.PreparationWorkflow{Store: store, Runner: runner})
	job := &river.Job[ReplaceCompetitionArgs]{Args: ReplaceCompetitionArgs{
		CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 2,
	}}

	require.NoError(t, worker.Work(context.Background(), job))
	require.Zero(t, runner.calls)
	require.Equal(t, 3, store.items["i"].Attempt)
}
