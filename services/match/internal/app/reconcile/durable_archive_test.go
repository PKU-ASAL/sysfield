package reconcile

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"testing"
	"time"
)

type archiveOps struct {
	RuntimeOperationStore
	ops          map[string]RuntimeOperation
	ensureCalls  int
	lastRevision int64
	created      map[string]int
}

func (s *archiveOps) FindUnfinished(_ context.Context, name string) (*RuntimeOperation, error) {
	for _, op := range s.ops {
		if op.Topology == name && op.Status != RuntimeStatusSucceeded {
			return &op, nil
		}
	}
	return nil, nil
}
func (s *archiveOps) Load(_ context.Context, id string) (RuntimeOperation, error) {
	return s.ops[id], nil
}
func (s *archiveOps) Ensure(_ context.Context, id string, g int, intent RuntimeOperationIntent, name string, rev int64) (RuntimeOperation, error) {
	s.ensureCalls++
	s.lastRevision = rev
	key := RuntimeOperationKey(id, g, intent, rev)
	if op, ok := s.ops[key]; ok {
		return op, nil
	}
	op := RuntimeOperation{ID: key, AssignmentID: id, Generation: g, Topology: name, Intent: intent, IntentRevision: rev, OperationKey: key, Status: RuntimeStatusPending}
	s.ops[key] = op
	if s.created == nil {
		s.created = map[string]int{}
	}
	s.created[key] = len(s.created) + 1
	return op, nil
}
func (s *archiveOps) Transition(_ context.Context, op RuntimeOperation, to RuntimeOperationStatus, ref, msg, class string) error {
	op.Status = to
	op.ExternalRef = ref
	s.ops[op.ID] = op
	return nil
}
func (s *archiveOps) FindLatest(_ context.Context, name string) (*RuntimeOperation, error) {
	var latest *RuntimeOperation
	for _, op := range s.ops {
		copied := op
		if copied.Topology != name {
			continue
		}
		if latest == nil || copied.IntentRevision > latest.IntentRevision || (copied.IntentRevision == latest.IntentRevision && (s.created[copied.ID] > s.created[latest.ID] || (s.created[copied.ID] == s.created[latest.ID] && copied.ID > latest.ID))) {
			latest = &copied
		}
	}
	return latest, nil
}
func (s *archiveOps) ResolveAbsentRelease(_ context.Context, op RuntimeOperation) error {
	current, ok := s.ops[op.ID]
	if !ok || current.Version != op.Version || (current.Status != RuntimeStatusPending && current.Status != RuntimeStatusFailed) || current.ExternalRef != "" {
		return ErrRuntimeOperationConflict
	}
	current.Status = RuntimeStatusSucceeded
	current.ExternalRef = ""
	current.Version++
	s.ops[op.ID] = current
	return nil
}
func (s *archiveOps) RecordRetry(context.Context, RuntimeOperation, string) error { return nil }
func (s *archiveOps) EnsureApply(ctx context.Context, id string, g int, name string, rev int64, revision, digest string, deadline time.Time) (RuntimeOperation, error) {
	return s.Ensure(ctx, id, g, RuntimeIntentApply, name, rev)
}

func (s *archiveOps) FindByOperationKey(_ context.Context, key string) (*RuntimeOperation, error) {
	if op, ok := s.ops[key]; ok {
		return &op, nil
	}
	return nil, nil
}

func (s *archiveOps) HandoffFailedApply(ctx context.Context, op RuntimeOperation, intent RuntimeOperationIntent, revision int64) (RuntimeOperation, error) {
	if op.Status != RuntimeStatusApplyFailed && op.Status != RuntimeStatusBlocked {
		return op, errors.New("unconfirmed handoff")
	}
	op.Status = RuntimeStatusHandedOff
	s.ops[op.ID] = op
	return s.Ensure(ctx, op.AssignmentID, op.Generation, intent, op.Topology, revision)
}

func TestArchiveFinishesOldSuspendBeforeCreatingArchiveIntent(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 1, IntentRevision: 9}
	name, _ := campaign.DeriveTopologyName("c", "t", "r", 0)
	old := RuntimeOperation{ID: "old-suspend", Topology: name, Status: RuntimeStatusRunning, ExternalRef: "run", OperationKey: "old-key", Intent: RuntimeIntentSuspend}
	store := &archiveOps{ops: map[string]RuntimeOperation{old.ID: old}}
	runtime := &runtimeProbeRecovery{}
	l := (&Loop{}).WithRuntimeOperations(store, runtime, &cleanupRecovery{})
	err := l.archiveDurable(context.Background(), nil, AssignmentRecord{Assignment: a, CampaignState: campaign.StateArchived})
	if err != nil {
		t.Fatal(err)
	}
	if store.ensureCalls != 0 {
		t.Fatal("archive bypassed unfinished suspension")
	}
	if store.ops[old.ID].Status != RuntimeStatusDestroyed {
		t.Fatal("existing run not observed")
	}
}
func TestArchiveAdvancesOnlyFirstUnfinishedGeneration(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 3, IntentRevision: 9}
	store := &archiveOps{ops: map[string]RuntimeOperation{}}
	runtime := &runtimeProbeRecovery{}
	name, _ := a.TopologyForGeneration(0)
	l := (&Loop{observer: releaseEvidenceObserver{present: map[string]bool{name: true}}}).WithRuntimeOperations(store, runtime, &cleanupRecovery{})
	if err := l.archiveDurable(context.Background(), nil, AssignmentRecord{Assignment: a}); err != nil {
		t.Fatal(err)
	}
	if store.ensureCalls != 1 || len(runtime.keys) != 1 || store.lastRevision != 9 {
		t.Fatalf("unexpected progress: ensure=%d keys=%v revision=%d", store.ensureCalls, runtime.keys, store.lastRevision)
	}
	for _, op := range store.ops {
		if op.Generation != 0 || op.Status != RuntimeStatusSubmitted {
			t.Fatalf("op=%+v", op)
		}
	}
}

// absentTopology is the observer answer that authorizes an absence-only
// release: sysbox's catalog has no workspace, state, run or placement.
type absentTopology struct{}

func (absentTopology) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return nil, nil
}

func (absentTopology) ObserveReleaseAbsence(context.Context, string) (bool, error) { return true, nil }

func (absentTopology) ListManaged(context.Context, string) ([]string, error) {
	return nil, nil
}

func TestFailedAbsentReleaseResolvesWithoutProviderRun(t *testing.T) {
	op := RuntimeOperation{ID: "archive:a:0:1", AssignmentID: "a", Generation: 0, Topology: "topo", Intent: RuntimeIntentArchive, Status: RuntimeStatusFailed, Version: 2}
	store := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
	l := &Loop{runtimeStore: store, observer: absentTopology{}}
	resolved, err := l.resolveAbsentRelease(context.Background(), op)
	if err != nil || !resolved {
		t.Fatalf("resolved=%v err=%v", resolved, err)
	}
	if store.ops[op.ID].Status != RuntimeStatusSucceeded {
		t.Fatalf("status=%s", store.ops[op.ID].Status)
	}
}

func TestFailedAdmittedReleaseStillRequiresOperator(t *testing.T) {
	admitted := RuntimeOperation{ID: "destroy:a:0:1", AssignmentID: "a", Generation: 0, Topology: "topo", Intent: RuntimeIntentDestroy, Status: RuntimeStatusFailed, ExternalRef: "run-1", Version: 2}
	store := &archiveOps{ops: map[string]RuntimeOperation{admitted.ID: admitted}}
	l := &Loop{runtimeStore: store, observer: absentTopology{}}
	resolved, err := l.resolveAbsentRelease(context.Background(), admitted)
	if err != nil || resolved {
		t.Fatalf("resolved=%v err=%v", resolved, err)
	}
	if store.ops[admitted.ID].Status != RuntimeStatusFailed {
		t.Fatalf("status=%s", store.ops[admitted.ID].Status)
	}
}

func TestReleaseEvidenceDistinguishesProviderFromAbsence(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 0}
	name, _ := campaign.DeriveTopologyName("c", "t", "r", 0)
	record := AssignmentRecord{Assignment: a}

	confirmed := &archiveOps{ops: map[string]RuntimeOperation{"op": {ID: "op", Topology: name, Intent: RuntimeIntentArchive, Status: RuntimeStatusSucceeded, ExternalRef: "run-1"}}}
	absent, err := (&Loop{runtimeStore: confirmed, observer: absentTopology{}}).releaseReliedOnAbsence(context.Background(), record)
	if err != nil || absent {
		t.Fatalf("provider-confirmed release reported absent=%v err=%v", absent, err)
	}

	empty := &archiveOps{ops: map[string]RuntimeOperation{"release": {ID: "release", Topology: name, Intent: RuntimeIntentArchive, Status: RuntimeStatusSucceeded}}}
	absent, err = (&Loop{runtimeStore: empty, observer: absentTopology{}}).releaseReliedOnAbsence(context.Background(), record)
	if err != nil || !absent {
		t.Fatalf("absent release reported absent=%v err=%v", absent, err)
	}
}

// failingObserver simulates an unreachable sysbox: the intent must already be
// journaled when the observation fails.
type failingObserver struct{ err error }

func (f failingObserver) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return nil, f.err
}
func (f failingObserver) ObserveReleaseAbsence(context.Context, string) (bool, error) {
	return false, f.err
}
func (f failingObserver) ListManaged(context.Context, string) ([]string, error) {
	return nil, f.err
}

func TestArchiveJournalsIntentBeforeObservingProvider(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 0}
	name, _ := campaign.DeriveTopologyName("c", "t", "r", 0)
	store := &archiveOps{ops: map[string]RuntimeOperation{}}
	l := &Loop{runtimeStore: store, observer: failingObserver{err: errors.New("provider unavailable")}}
	err := l.archiveDurable(context.Background(), nil, AssignmentRecord{Assignment: a, CampaignState: campaign.StateArchived})
	if err == nil {
		t.Fatal("provider error was ignored")
	}
	op, ok := store.ops[RuntimeOperationKey("a", 0, RuntimeIntentArchive, 0)]
	if !ok || op.Topology != name {
		t.Fatalf("archive intent was not journaled: %+v", store.ops)
	}
	if op.Status != RuntimeStatusPending {
		t.Fatalf("intent must stay pending under provider outage, got %s", op.Status)
	}
}

func TestSuspendJournalsIntentBeforeObservingProvider(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 0}
	name, _ := campaign.DeriveTopologyName("c", "t", "r", 0)
	journal := &archiveOps{ops: map[string]RuntimeOperation{}}
	l := &Loop{runtimeStore: journal, runtimeExecutor: &RuntimeOperationExecutor{}, observer: failingObserver{err: errors.New("provider unavailable")}}
	err := l.suspendDurable(context.Background(), AssignmentRecord{Assignment: a, SuspendPending: true, Version: 1}, name)
	if err == nil {
		t.Fatal("provider error was ignored")
	}
	if len(journal.ops) != 1 {
		t.Fatalf("suspend intent was not journaled: %+v", journal.ops)
	}
	for _, op := range journal.ops {
		if op.Status != RuntimeStatusPending {
			t.Fatalf("intent must stay pending under provider outage, got %s", op.Status)
		}
	}
}

// An apply that was never admitted has no Run to observe. Archive may abandon it
// only after the worker's trusted catalog confirms the topology is absent.
func TestArchiveAbandonsUnadmittedApplyAfterCatalogAbsence(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 0, IntentRevision: 7}
	name, _ := a.TopologyForGeneration(0)
	op := RuntimeOperation{ID: "apply:a:0:7", AssignmentID: "a", Generation: 0, Topology: name,
		Intent: RuntimeIntentApply, Status: RuntimeStatusPending, OperationKey: "apply:a:0:7",
		IntentRevision: 7, Version: 1}
	journal := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
	runtime := &runtimeProbeRecovery{}
	terminal := &terminalReleaseStore{}
	l := (&Loop{observer: absentTopology{}}).WithRuntimeOperations(journal, runtime, &cleanupRecovery{})
	l.applyStore = journal
	if err := l.archiveDurable(context.Background(), &executor{store: terminal, clock: ClockFunc(time.Now)}, AssignmentRecord{Assignment: a, CampaignState: campaign.StateArchived}); err != nil {
		t.Fatal(err)
	}
	if journal.ops[op.ID].Status != RuntimeStatusHandedOff {
		t.Fatalf("apply status=%s, want handed_off", journal.ops[op.ID].Status)
	}
	archiveKey := RuntimeOperationKey(a.ID, 0, RuntimeIntentArchive, a.IntentRevision)
	if got := journal.ops[archiveKey]; got.Status != RuntimeStatusSucceeded {
		t.Fatalf("archive status=%s, want succeeded without a Destroy", got.Status)
	}
	if len(runtime.keys) != 0 {
		t.Fatalf("archive submitted a Destroy for an absent topology: %v", runtime.keys)
	}
}

func TestArchiveDoesNotAbandonUnadmittedApplyWhileTopologyIsPresent(t *testing.T) {
	a := campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r", Generation: 0, IntentRevision: 7}
	name, _ := a.TopologyForGeneration(0)
	op := RuntimeOperation{ID: "apply:a:0:7", AssignmentID: "a", Generation: 0, Topology: name,
		Intent: RuntimeIntentApply, Status: RuntimeStatusPending, OperationKey: "apply:a:0:7",
		IntentRevision: 7, Version: 1}
	store := &archiveOps{ops: map[string]RuntimeOperation{op.ID: op}}
	l := (&Loop{observer: releaseEvidenceObserver{present: map[string]bool{name: true}}}).WithRuntimeOperations(store, &runtimeProbeRecovery{}, &cleanupRecovery{})
	l.applyStore = store
	if err := l.archiveDurable(context.Background(), nil, AssignmentRecord{Assignment: a}); !errors.Is(err, ErrApplyAdmissionUnconfirmed) {
		t.Fatalf("err=%v, want ErrApplyAdmissionUnconfirmed", err)
	}
	if store.ops[op.ID].Status != RuntimeStatusPending {
		t.Fatalf("apply status=%s, want pending", store.ops[op.ID].Status)
	}
}
