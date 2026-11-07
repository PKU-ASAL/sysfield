package reconcile_test

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// fakeClock is a mutex-guarded reconcile.Clock so a test can hold time fixed
// or move it forward explicitly instead of racing against the real clock —
// deadline arithmetic must be exercised deterministically.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock(now time.Time) *fakeClock {
	return &fakeClock{now: now}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeAssignmentStore is an in-memory AssignmentStore. Every mutation goes
// through a mutex so the concurrency property (two loops racing on the same
// assignment) can be exercised for real with go test -race, not just argued
// about in a comment.
type fakeAssignmentStore struct {
	runtimeJournal *flowJournal
	mu             sync.Mutex
	records        map[string]reconcile.AssignmentRecord
	subnets        map[subnetKey]int
	events         []reconcile.Event
}

type subnetKey struct {
	assignmentID string
	generation   int
}

func newFakeAssignmentStore(records ...reconcile.AssignmentRecord) *fakeAssignmentStore {
	m := make(map[string]reconcile.AssignmentRecord, len(records))
	for _, record := range records {
		if record.Assignment.ParticipantTeams[0] == "" {
			record.Assignment.ParticipantTeams = [2]string{record.Assignment.TeamID}
		}
		m[record.Assignment.ID] = record
	}
	return &fakeAssignmentStore{records: m, subnets: map[subnetKey]int{}}
}

// LoadActive mirrors the AssignmentStore.LoadActive contract: open
// assignments converge and archived assignments clean up. Committed campaigns
// remain configuration-only until the explicit open transition.
func (s *fakeAssignmentStore) LoadActive(context.Context) ([]reconcile.AssignmentRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]reconcile.AssignmentRecord, 0, len(s.records))
	for _, record := range s.records {
		if record.CampaignState != campaign.StateOpen && record.CampaignState != campaign.StateArchived && !record.Assignment.Retired {
			continue
		}
		out = append(out, record)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Assignment.ID < out[j].Assignment.ID })
	return out, nil
}

func (s *fakeAssignmentStore) commit(id string, expectedVersion int64, event reconcile.Event, mutate func(*campaign.Assignment)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, found := s.records[id]
	if !found {
		return false, fmt.Errorf("fake store: unknown assignment %s", id)
	}
	if record.Version != expectedVersion {
		return false, nil
	}
	mutate(&record.Assignment)
	record.Version++
	s.records[id] = record
	s.events = append(s.events, event)
	return true, nil
}

func (s *fakeAssignmentStore) CommitReady(_ context.Context, id string, expectedVersion int64, event reconcile.Event) (bool, error) {
	ready := campaign.OutcomeReady
	return s.commit(id, expectedVersion, event, func(a *campaign.Assignment) { a.Outcome = &ready })
}

func (s *fakeAssignmentStore) CommitFailed(_ context.Context, id string, expectedVersion int64, class campaign.FailureClass, message string, event reconcile.Event) (bool, error) {
	failed := campaign.OutcomeFailed
	return s.commit(id, expectedVersion, event, func(a *campaign.Assignment) {
		a.Outcome = &failed
		a.FailureClass = class
		a.FailureMessage = message
	})
}

func (s *fakeAssignmentStore) CommitAbandoned(_ context.Context, id string, expectedVersion int64, class campaign.FailureClass, message string, event reconcile.Event) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, found := s.records[id]
	if !found {
		return false, fmt.Errorf("fake store: unknown assignment %s", id)
	}
	if record.Version != expectedVersion || (record.CampaignState != campaign.StateArchived && !record.Assignment.Retired) || record.Assignment.Outcome != nil {
		return false, nil
	}
	failed := campaign.OutcomeFailed
	record.Assignment.Outcome = &failed
	record.Assignment.FailureClass = class
	record.Assignment.FailureMessage = message
	record.CleanupComplete = true
	record.CleanupTracked = true
	record.Version++
	s.records[id] = record
	s.events = append(s.events, event)
	for key := range s.subnets {
		if key.assignmentID == id {
			delete(s.subnets, key)
		}
	}
	return true, nil
}

func (s *fakeAssignmentStore) CommitRebuild(ctx context.Context, id string, expectedVersion int64, nextGeneration int, event reconcile.Event) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, found := s.records[id]
	if !found {
		return false, fmt.Errorf("fake store: unknown assignment %s", id)
	}
	if record.Version != expectedVersion {
		return false, nil
	}
	if record.CampaignState == campaign.StateArchived || record.CampaignState == campaign.StateDiscarded {
		return false, nil
	}
	if _, err := s.reserveSubnetLocked(id, nextGeneration); err != nil {
		return false, err
	}
	if s.runtimeJournal != nil {
		name, err := campaign.DeriveTopologyName(record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, record.Assignment.Generation)
		if err != nil {
			return false, err
		}
		pending, err := s.runtimeJournal.FindUnfinished(ctx, name)
		if err != nil {
			return false, err
		}
		if pending == nil {
			if _, err := s.runtimeJournal.Ensure(ctx, id, record.Assignment.Generation, reconcile.RuntimeIntentRebuild, name, record.Assignment.IntentRevision+1); err != nil {
				return false, err
			}
		}
	}
	record.Assignment.Generation = nextGeneration
	record.Assignment.IntentRevision++
	record.Version++
	s.records[id] = record
	s.events = append(s.events, event)
	return true, nil
}

func (s *fakeAssignmentStore) CommitDestroyed(_ context.Context, id string, expectedVersion int64, event reconcile.Event) (bool, error) {
	destroyed := campaign.OutcomeDestroyed
	ok, err := s.commit(id, expectedVersion, event, func(a *campaign.Assignment) { a.Outcome = &destroyed })
	if !ok || err != nil {
		return ok, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	r.CleanupComplete = true
	r.CleanupTracked = true
	s.records[id] = r
	for key := range s.subnets {
		if key.assignmentID == id {
			delete(s.subnets, key)
		}
	}
	return true, nil
}

func (s *fakeAssignmentStore) ReserveSubnet(_ context.Context, id string, generation int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reserveSubnetLocked(id, generation)
}

func (s *fakeAssignmentStore) reserveSubnetLocked(id string, generation int) (int, error) {
	key := subnetKey{assignmentID: id, generation: generation}
	if index, found := s.subnets[key]; found {
		return index, nil
	}
	used := make(map[int]struct{}, len(s.subnets))
	for _, index := range s.subnets {
		used[index] = struct{}{}
	}
	for index := 0; index < reconcile.SubnetIndexCapacity; index++ {
		if _, found := used[index]; !found {
			s.subnets[key] = index
			return index, nil
		}
	}
	return 0, reconcile.ErrSubnetExhausted
}

func (s *fakeAssignmentStore) get(id string) reconcile.AssignmentRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.records[id]
}

func (s *fakeAssignmentStore) hasSubnet(id string, generation int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, found := s.subnets[subnetKey{assignmentID: id, generation: generation}]
	return found
}

// cancelSensitiveStore wraps a fakeAssignmentStore and fails the two terminal
// commit methods when handed an already-cancelled context. It exists to
// prove property 3: the loop must call these two with
// context.WithoutCancel, never with the request context directly.
type cancelSensitiveStore struct {
	*fakeAssignmentStore
}

func (s *cancelSensitiveStore) CommitReady(ctx context.Context, id string, expectedVersion int64, event reconcile.Event) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("cancelSensitiveStore: commit ready called with a done context: %w", err)
	}
	return s.fakeAssignmentStore.CommitReady(ctx, id, expectedVersion, event)
}

func (s *cancelSensitiveStore) CommitFailed(ctx context.Context, id string, expectedVersion int64, class campaign.FailureClass, message string, event reconcile.Event) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("cancelSensitiveStore: commit failed called with a done context: %w", err)
	}
	return s.fakeAssignmentStore.CommitFailed(ctx, id, expectedVersion, class, message, event)
}

func (s *cancelSensitiveStore) CommitDestroyed(ctx context.Context, id string, expectedVersion int64, event reconcile.Event) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("cancelSensitiveStore: commit destroyed called with a done context: %w", err)
	}
	return s.fakeAssignmentStore.CommitDestroyed(ctx, id, expectedVersion, event)
}

// applyCall records one Apply invocation for assertions on what the executor
// asked sysbox to do.
type applyCall struct {
	Name     string
	Revision string
	Inputs   map[string]string
}

// fakeSysbox implements both TopologyObserver and TopologyActuator over an
// in-memory map, standing in for sysbox's topology API.
type fakeSysbox struct {
	onObserve    func()
	mu           sync.Mutex
	journal      *flowJournal
	topologies   map[string]campaign.TopologyStatus
	applyCalls   []applyCall
	destroyCalls []string
	deleteCalls  []string
	deleteErr    error
	destroyPhase campaign.Phase
}

func newFakeSysbox() *fakeSysbox {
	return &fakeSysbox{journal: newFlowJournal(), topologies: map[string]campaign.TopologyStatus{}}
}

func (s *fakeSysbox) Observe(_ context.Context, name string) (*campaign.TopologyStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	status, found := s.topologies[name]
	if !found {
		return nil, nil
	}
	if s.onObserve != nil {
		s.onObserve()
	}
	copied := status
	copied.Conditions = append([]campaign.Condition(nil), status.Conditions...)
	return &copied, nil
}

func (s *fakeSysbox) ObserveReleaseAbsence(ctx context.Context, name string) (bool, error) {
	status, err := s.Observe(ctx, name)
	return status == nil, err
}

func (s *fakeSysbox) ListManaged(_ context.Context, prefix string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var names []string
	for name := range s.topologies {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func (s *fakeSysbox) Apply(_ context.Context, name, revision string, inputs map[string]string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.applyCalls = append(s.applyCalls, applyCall{Name: name, Revision: revision, Inputs: inputs})
	if _, exists := s.topologies[name]; !exists {
		s.topologies[name] = campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging}
	}
	return nil
}

func (s *fakeSysbox) Destroy(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Destroy 拆资源但保留 workspace 元数据（真实 sysbox 语义）：不删
	// topology，Observe 仍返回它。删除元数据是 Delete 的职责。
	s.destroyCalls = append(s.destroyCalls, name)
	if status, found := s.topologies[name]; found {
		if s.destroyPhase == "" {
			status.Phase = campaign.PhaseGone
		} else {
			status.Phase = s.destroyPhase
		}
		s.topologies[name] = status
	}
	return nil
}

func (s *fakeSysbox) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.deleteCalls = append(s.deleteCalls, name)
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.topologies, name)
	return nil
}

// setStatus lets a test simulate sysbox reporting a new status on its own,
// out of band from anything the loop did — the way a real topology converges
// asynchronously after Apply returns.
func (s *fakeSysbox) setStatus(name string, status campaign.TopologyStatus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topologies[name] = status
}

// fakeEventAppender records every appended event in order.
type fakeEventAppender struct {
	mu     sync.Mutex
	events []reconcile.Event
}

func (a *fakeEventAppender) Append(_ context.Context, event reconcile.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
	return nil
}

func (a *fakeEventAppender) all() []reconcile.Event {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]reconcile.Event, len(a.events))
	copy(out, a.events)
	return out
}

// cancelSensitiveEvents mirrors cancelSensitiveStore for the event ledger:
// terminal outcomes and their events must both survive a cancelled loop
// context.
type cancelSensitiveEvents struct {
	*fakeEventAppender
}

func (a *cancelSensitiveEvents) Append(ctx context.Context, event reconcile.Event) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("cancelSensitiveEvents: append called with a done context: %w", err)
	}
	return a.fakeEventAppender.Append(ctx, event)
}

func (s *fakeAssignmentStore) CompleteSuspend(_ context.Context, id string, version int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok || r.Version != version || !r.SuspendPending {
		return false, nil
	}
	r.SuspendPending = false
	r.Version++
	s.records[id] = r
	return true, nil
}

func (s *fakeAssignmentStore) allEvents() []reconcile.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]reconcile.Event(nil), s.events...)
}

func (s *fakeAssignmentStore) LoadCandidate(ctx context.Context, id string) (reconcile.AssignmentRecord, bool, error) {
	records, err := s.LoadActive(ctx)
	if err != nil {
		return reconcile.AssignmentRecord{}, false, err
	}
	for _, r := range records {
		if r.Assignment.ID == id {
			return r, true, nil
		}
	}
	return reconcile.AssignmentRecord{}, false, nil
}

func (s *fakeAssignmentStore) ReadSubnet(_ context.Context, id string, generation int) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index, ok := s.subnets[subnetKey{id, generation}]
	if !ok {
		return 0, fmt.Errorf("subnet missing")
	}
	return index, nil
}

// Fixtures share a durable journal across loop instances, just as a controller restart reuses PostgreSQL.
func (s *fakeSysbox) testJournal() *flowJournal { return s.journal }
func (s *fakeSysbox) SubmitApply(ctx context.Context, r reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	err := s.Apply(ctx, r.Topology, r.Revision, r.Inputs)
	return reconcile.OperationReceipt{ExternalRef: r.OperationKey}, err
}
func (s *fakeSysbox) ObserveApply(ctx context.Context, ref, name, key string) (reconcile.OperationObservation, error) {
	status, err := s.Observe(ctx, name)
	state := reconcile.OperationStateRunning
	if status != nil && status.Phase == campaign.PhaseReady {
		state = reconcile.OperationStateSucceeded
	}
	if status != nil && status.Phase == campaign.PhaseFailed {
		state = reconcile.OperationStateFailed
	}
	return reconcile.OperationObservation{ExternalRef: ref, Topology: name, OperationKey: key, State: state}, err
}
func (s *fakeSysbox) SubmitDestroy(ctx context.Context, r reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	err := s.Destroy(ctx, r.Topology)
	return reconcile.OperationReceipt{ExternalRef: r.OperationKey}, err
}
func (s *fakeSysbox) ObserveOperation(ctx context.Context, ref, name, key string) (reconcile.OperationObservation, error) {
	s.mu.Lock()
	pending := s.destroyPhase != "" && s.destroyPhase != campaign.PhaseGone
	s.mu.Unlock()
	state := reconcile.OperationStateSucceeded
	if pending {
		state = reconcile.OperationStateRunning
	}
	return reconcile.OperationObservation{ExternalRef: ref, Topology: name, OperationKey: key, State: state}, nil
}
func (s *fakeSysbox) InspectResources(context.Context, string) ([]reconcile.RuntimeResource, error) {
	return nil, nil
}
func (s *fakeSysbox) DeleteMetadata(ctx context.Context, name string) error {
	return s.Delete(ctx, name)
}

type testRuntime interface {
	reconcile.TopologyObserver
	reconcile.ApplyRuntime
	reconcile.DestroyRuntime
	reconcile.CleanupRuntime
	testJournal() *flowJournal
}

func newTestLoop(store reconcile.AssignmentStore, box testRuntime, events reconcile.EventAppender, clock reconcile.Clock, key []byte) *reconcile.Loop {
	journal := box.testJournal()
	if s, ok := store.(interface{ setRuntimeJournal(*flowJournal) }); ok {
		s.setRuntimeJournal(journal)
	}
	return reconcile.NewLoop(store, box, clock, key).CoordinateResources(coordination.NewResources()).WithRuntimeOperations(journal, box, box).WithApplyOperations(journal, box)
}
func runRounds(t testing.TB, loop *reconcile.Loop, n int) {
	t.Helper()
	for range n {
		if _, err := loop.RunRound(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func (s *fakeAssignmentStore) setRuntimeJournal(j *flowJournal) { s.runtimeJournal = j }
