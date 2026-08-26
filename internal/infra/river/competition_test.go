package river

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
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

func TestCompetitionPreparationJobsUseDurableExecutionLaneQueues(t *testing.T) {
	parallel := PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i", Attempt: 1, Lane: competition.PreparationLaneParallel}
	serialized := parallel
	serialized.Lane = competition.PreparationLaneSerialized
	require.Equal(t, "competition-parallel", parallel.InsertOpts().Queue)
	require.Equal(t, "competition-serialized", serialized.InsertOpts().Queue)
}

func TestCompetitionPreparationWorkersAllowFullScenarioVerificationBudget(t *testing.T) {
	preparation := NewPreparationWorkflowWorker(nil)
	replacement := NewPreparationReplacementWorker(nil)
	require.Equal(t, 20*time.Minute, preparation.Timeout(nil))
	require.Equal(t, 20*time.Minute, replacement.Timeout(nil))
}

func TestCompetitionAbortJobUsesStableOperationIdentity(t *testing.T) {
	args := AbortCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", OperationID: "abort:preparation-a", OperationVersion: 2}
	require.Equal(t, "abort_competition_preparation", args.Kind())
	require.True(t, args.InsertOpts().UniqueOpts.ByArgs)
	require.Equal(t, []rivertype.JobState{
		rivertype.JobStateAvailable,
		rivertype.JobStatePending,
		rivertype.JobStateRetryable,
		rivertype.JobStateRunning,
		rivertype.JobStateScheduled,
	}, args.InsertOpts().UniqueOpts.ByState)
	require.Equal(t, 100, args.InsertOpts().MaxAttempts)
}

func TestCompletedAbortEpochDoesNotSwallowConcurrentRetryEpoch(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, testdb.IsolatedDSN(t, dsn))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	require.NoError(t, err)
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	require.NoError(t, err)
	client, err := river.NewClient(driver, &river.Config{})
	require.NoError(t, err)

	base := AbortCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", OperationID: "abort:preparation-a", OperationVersion: 1}
	first, err := client.Insert(ctx, base, nil)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE river_job SET state='completed',finalized_at=now() WHERE id=$1`, first.Job.ID)
	require.NoError(t, err)

	retry := base
	retry.OperationVersion = 2
	results := make([]*rivertype.JobInsertResult, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for index := range results {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			results[index], errs[index] = client.Insert(ctx, retry, nil)
		}(index)
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.NotEqual(t, first.Job.ID, results[0].Job.ID)
	require.Equal(t, results[0].Job.ID, results[1].Job.ID)
	require.NotEqual(t, results[0].UniqueSkippedAsDuplicate, results[1].UniqueSkippedAsDuplicate)

	var jobs int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM river_job WHERE kind=$1`, retry.Kind()).Scan(&jobs))
	require.Equal(t, 2, jobs)
}

func TestPreparationAbortWorkerSnoozesCoordinatorRetry(t *testing.T) {
	coordinator := &abortCoordinatorRunnerStub{err: &sandbox.RetryAfterError{After: 2 * time.Second, Cause: errors.New("pending")}}
	worker := NewPreparationAbortWorker(coordinator)
	err := worker.Work(context.Background(), &river.Job[AbortCompetitionArgs]{Args: AbortCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", OperationID: "abort-a", OperationVersion: 1}})
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.Equal(t, 2*time.Second, snooze.Duration)
	require.Equal(t, []string{"abort-a"}, coordinator.operations)
}

type abortCoordinatorRunnerStub struct {
	operations []string
	err        error
}

func (s *abortCoordinatorRunnerStub) Run(_ context.Context, operationID string) error {
	s.operations = append(s.operations, operationID)
	return s.err
}

type workflowStoreStub struct {
	preparation competition.Preparation
	items       []competition.PreparationItem
}

func (s *workflowStoreStub) GetPreparation(context.Context, string) (competition.Preparation, error) {
	return s.preparation, nil
}
func (s *workflowStoreStub) UpdatePreparation(context.Context, competition.Preparation, int64) error {
	return nil
}
func (s *workflowStoreStub) ListPreparationItems(context.Context, string) ([]competition.PreparationItem, error) {
	return s.items, nil
}
func (s *workflowStoreStub) ResolvePreparationAttemptAt(context.Context, string, time.Time) (int, error) {
	return 1, nil
}
func (s *workflowStoreStub) UpdatePreparationItem(context.Context, competition.PreparationItem, int64) error {
	return nil
}
func (s *workflowStoreStub) AllocatePreparationReplacement(context.Context, competition.PreparationItem, int64) (competition.PreparationItem, error) {
	return competition.PreparationItem{}, nil
}

type itemRunnerStub struct {
	initializeErr error
}

func (s *itemRunnerStub) Provision(context.Context, competition.PreparationItem) (string, int64, error) {
	return "", 0, errors.New("unexpected provision")
}
func (s *itemRunnerStub) Initialize(context.Context, competition.PreparationItem) error {
	return s.initializeErr
}
func (s *itemRunnerStub) VerifyCanary(context.Context, competition.PreparationItem) error { return nil }
func (s *itemRunnerStub) VerifyServices(context.Context, competition.PreparationItem) error {
	return nil
}
func (s *itemRunnerStub) VerifyNetwork(context.Context, competition.PreparationItem) error { return nil }

func TestPreparationWorkflowWorkerSnoozesSandboxConvergence(t *testing.T) {
	now := time.Now().UTC()
	workflow := &competition.PreparationWorkflow{
		Store: &workflowStoreStub{
			preparation: competition.Preparation{ID: "prep-1", CompetitionID: "c1", State: competition.PreparationRunning, ExpectedItems: 1, Version: 1, CreatedAt: now, UpdatedAt: now},
			items: []competition.PreparationItem{
				{ID: "item-1", PreparationID: "prep-1", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-1", SandboxGeneration: 1, Stage: competition.StageInitializing, Attempt: 1, Version: 1, CreatedAt: now, UpdatedAt: now},
			},
		},
		Runner: &itemRunnerStub{initializeErr: &sandbox.RetryAfterError{After: 2 * time.Second, Cause: errors.New("sandbox is provisioning")}},
		Now:    func() time.Time { return now },
	}

	worker := NewPreparationWorkflowWorker(workflow)
	err := worker.Work(context.Background(), &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c1", PreparationID: "prep-1", ItemID: "item-1", Attempt: 1}})

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	require.Equal(t, 2*time.Second, snooze.Duration)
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
