package reconcile_test

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"sync"
	"testing"
	"time"
)

type flowJournal struct {
	mu       sync.Mutex
	ops      map[string]reconcile.RuntimeOperation
	handoffs int
	retries  int
	created  map[string]int
}

func newFlowJournal() *flowJournal { return &flowJournal{ops: map[string]reconcile.RuntimeOperation{}} }
func (j *flowJournal) Ensure(ctx context.Context, a string, g int, intent reconcile.RuntimeOperationIntent, name string, rev int64) (reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ensure(ctx, a, g, intent, name, rev)
}
func (j *flowJournal) ensure(_ context.Context, a string, g int, intent reconcile.RuntimeOperationIntent, name string, rev int64) (reconcile.RuntimeOperation, error) {
	key := reconcile.RuntimeOperationKey(a, g, intent, rev)
	if op, ok := j.ops[key]; ok {
		return op, nil
	}
	op := reconcile.RuntimeOperation{ID: key, OperationKey: key, AssignmentID: a, Generation: g, Intent: intent, Topology: name, IntentRevision: rev, Version: 1, Status: reconcile.RuntimeStatusPending}
	j.ops[key] = op
	if j.created == nil {
		j.created = map[string]int{}
	}
	j.created[key] = len(j.created) + 1
	return op, nil
}
func (j *flowJournal) EnsureApply(ctx context.Context, a string, g int, name string, rev int64, revision, digest string, deadline time.Time) (reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	key := reconcile.RuntimeOperationKey(a, g, reconcile.RuntimeIntentApply, rev)
	if op, ok := j.ops[key]; ok {
		return op, nil
	}
	op, err := j.ensure(ctx, a, g, reconcile.RuntimeIntentApply, name, rev)
	op.Revision = revision
	op.InputDigest = digest
	op.Deadline = deadline
	j.ops[op.ID] = op
	return op, err
}
func (j *flowJournal) Load(_ context.Context, id string) (reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	op, ok := j.ops[id]
	if !ok {
		return op, errors.New("missing operation")
	}
	return op, nil
}
func (j *flowJournal) FindByOperationKey(_ context.Context, key string) (*reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op, ok := j.ops[key]; ok {
		return &op, nil
	}
	return nil, nil
}
func (j *flowJournal) FindUnfinished(_ context.Context, name string) (*reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, op := range j.ops {
		if op.Topology == name && op.Status != reconcile.RuntimeStatusSucceeded && op.Status != reconcile.RuntimeStatusHandedOff {
			return &op, nil
		}
	}
	return nil, nil
}
func (j *flowJournal) FindLatest(_ context.Context, name string) (*reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	var latest *reconcile.RuntimeOperation
	for _, op := range j.ops {
		copied := op
		if copied.Topology != name {
			continue
		}
		if latest == nil || copied.IntentRevision > latest.IntentRevision || (copied.IntentRevision == latest.IntentRevision && (j.created[copied.ID] > j.created[latest.ID] || (j.created[copied.ID] == j.created[latest.ID] && copied.ID > latest.ID))) {
			latest = &copied
		}
	}
	return latest, nil
}
func (j *flowJournal) ResolveAbsentRelease(_ context.Context, op reconcile.RuntimeOperation) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	current, ok := j.ops[op.ID]
	if !ok || current.Version != op.Version || (current.Status != reconcile.RuntimeStatusPending && current.Status != reconcile.RuntimeStatusFailed) || current.ExternalRef != "" {
		return reconcile.ErrRuntimeOperationConflict
	}
	current.Status = reconcile.RuntimeStatusSucceeded
	current.ExternalRef = ""
	current.Version++
	j.ops[op.ID] = current
	return nil
}
func (j *flowJournal) RetryFailedRelease(_ context.Context, failed reconcile.RuntimeOperation) (reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	current, ok := j.ops[failed.ID]
	if !ok || current.Version != failed.Version || current.Status != reconcile.RuntimeStatusFailed || current.Intent == reconcile.RuntimeIntentApply {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	current.Status = reconcile.RuntimeStatusHandedOff
	current.Version++
	j.ops[current.ID] = current
	j.retries++
	key := reconcile.ReleaseAttemptKey(current.AssignmentID, current.Generation, current.Intent, current.IntentRevision, current.Retry+1)
	next := reconcile.RuntimeOperation{ID: key, OperationKey: key, AssignmentID: current.AssignmentID, Generation: current.Generation, Intent: current.Intent, Topology: current.Topology, IntentRevision: current.IntentRevision, Retry: current.Retry + 1, Version: 1, Status: reconcile.RuntimeStatusPending}
	j.ops[key] = next
	j.created[key] = len(j.created) + 1
	return next, nil
}
func (j *flowJournal) RecordRetry(context.Context, reconcile.RuntimeOperation, string) error {
	return nil
}
func (j *flowJournal) Transition(_ context.Context, op reconcile.RuntimeOperation, status reconcile.RuntimeOperationStatus, ref, msg, class string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	op.Status = status
	op.ExternalRef = ref
	op.Version++
	j.ops[op.ID] = op
	return nil
}
func (j *flowJournal) HandoffFailedApply(ctx context.Context, op reconcile.RuntimeOperation, intent reconcile.RuntimeOperationIntent, rev int64) (reconcile.RuntimeOperation, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if op.Status != reconcile.RuntimeStatusApplyFailed && op.Status != reconcile.RuntimeStatusBlocked {
		return op, errors.New("unconfirmed handoff")
	}
	j.handoffs++
	op.Status = reconcile.RuntimeStatusHandedOff
	j.ops[op.ID] = op
	return j.ensure(ctx, op.AssignmentID, op.Generation, intent, op.Topology, rev)
}

type flowRuntime struct {
	*fakeSysbox
	applyCallsBounded []reconcile.ApplyRequest
	destroyKeys       []string
	failApply         bool
	loseFirstApply    bool
	conflictApply     bool
	failDestroys      int
	failedDestroys    map[string]bool
	unreleased        bool
}

func (r *flowRuntime) SubmitApply(_ context.Context, req reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	r.applyCallsBounded = append(r.applyCallsBounded, req)
	if r.loseFirstApply {
		r.loseFirstApply = false
		return reconcile.OperationReceipt{}, errors.New("lost accepted response")
	}
	if r.conflictApply {
		return reconcile.OperationReceipt{}, reconcile.ErrApplyPayloadConflict
	}
	return reconcile.OperationReceipt{ExternalRef: req.OperationKey}, nil
}
func (r *flowRuntime) ObserveApply(_ context.Context, ref, name, key string) (reconcile.OperationObservation, error) {
	state := reconcile.OperationStateSucceeded
	if r.failApply {
		state = reconcile.OperationStateFailed
	} else {
		r.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	}
	return reconcile.OperationObservation{ExternalRef: ref, Topology: name, OperationKey: key, State: state}, nil
}
func (r *flowRuntime) SubmitDestroy(_ context.Context, req reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	r.destroyKeys = append(r.destroyKeys, req.OperationKey)
	if r.failDestroys > 0 {
		r.failDestroys--
		if r.failedDestroys == nil {
			r.failedDestroys = map[string]bool{}
		}
		r.failedDestroys[req.OperationKey] = true
		r.unreleased = true
	} else {
		r.unreleased = false
	}
	return reconcile.OperationReceipt{ExternalRef: req.OperationKey}, nil
}
func (r *flowRuntime) ObserveOperation(_ context.Context, ref, name, key string) (reconcile.OperationObservation, error) {
	if r.failedDestroys[ref] {
		return reconcile.OperationObservation{ExternalRef: ref, Topology: name, OperationKey: key, State: reconcile.OperationStateFailed, ErrorCode: "action_uncertain"}, nil
	}
	return reconcile.OperationObservation{ExternalRef: ref, Topology: name, OperationKey: key, State: reconcile.OperationStateSucceeded}, nil
}

// InspectResources mirrors the worker: a topology whose last Destroy failed
// has no current cleanup receipt.
func (r *flowRuntime) InspectResources(context.Context, string) ([]reconcile.RuntimeResource, error) {
	if r.unreleased {
		return nil, errors.New("cleanup lacks current recorded receipt")
	}
	return nil, nil
}
func (r *flowRuntime) DeleteMetadata(ctx context.Context, name string) error {
	return r.fakeSysbox.Delete(ctx, name)
}
func newDurableFlow(t *testing.T) (*fakeAssignmentStore, *flowJournal, *flowRuntime, *reconcile.Loop, campaign.Assignment) {
	t.Helper()
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	a.IntentRevision = 1
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 1})
	journal := newFlowJournal()
	store.setRuntimeJournal(journal)
	runtime := &flowRuntime{fakeSysbox: newFakeSysbox()}
	loop := reconcile.NewLoop(store, runtime, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithRuntimeOperations(journal, runtime, runtime).WithApplyOperations(journal, runtime)
	return store, journal, runtime, loop, a
}
func TestDurableApplyLostResponseReusesImmutableIntent(t *testing.T) {
	_, _, runtime, loop, _ := newDurableFlow(t)
	runtime.loseFirstApply = true
	loop.WithApplyTTL(30 * time.Second)
	if _, err := loop.RunRound(context.Background()); err == nil {
		t.Fatal("missing response loss")
	}
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runtime.applyCallsBounded) != 2 {
		t.Fatalf("calls=%d", len(runtime.applyCallsBounded))
	}
	first, second := runtime.applyCallsBounded[0], runtime.applyCallsBounded[1]
	if !first.Deadline.Equal(loopNow.Add(30 * time.Second)) {
		t.Fatalf("apply TTL ignored: %s", first.Deadline)
	}
	if first.OperationKey != second.OperationKey || !first.Deadline.Equal(second.Deadline) || reconcile.ApplyInputDigest(first.Inputs) != reconcile.ApplyInputDigest(second.Inputs) {
		t.Fatal("replay changed immutable request")
	}
}
func TestFailedApplyAdvancesGenerationBeforeHandoffAndResumesAfterRestart(t *testing.T) {
	store, journal, runtime, loop, a := newDurableFlow(t)
	runtime.failApply = true
	for range 3 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	current := store.get(a.ID)
	if current.Assignment.Generation != 1 {
		t.Fatalf("generation=%d", current.Assignment.Generation)
	}
	if journal.handoffs != 0 {
		t.Fatal("handoff happened before durable generation change")
	}
	old, _ := journal.FindUnfinished(context.Background(), topologyNameFor(t, a))
	if old == nil || old.Status != reconcile.RuntimeStatusApplyFailed {
		t.Fatal("old verified failure lost ownership in crash window")
	}
	restarted := reconcile.NewLoop(store, runtime, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithRuntimeOperations(journal, runtime, runtime).WithApplyOperations(journal, runtime)
	if _, err := restarted.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if journal.handoffs != 1 || len(runtime.destroyKeys) != 1 || len(runtime.applyCallsBounded) != 1 {
		t.Fatal("new generation applied before old cleanup admission")
	}
}
func TestArchiveAfterCompletedSuspendDoesNotRedestroyAbsentTopology(t *testing.T) {
	store, _, runtime, loop, a := newDurableFlow(t)
	store.mu.Lock()
	r := store.records[a.ID]
	r.Assignment.Active = false
	r.SuspendPending = true
	r.Assignment.SuspendRevision = 2
	r.Assignment.IntentRevision = 2
	store.records[a.ID] = r
	store.mu.Unlock()
	for range 6 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	store.mu.Lock()
	r = store.records[a.ID]
	r.CampaignState = campaign.StateArchived
	r.Assignment.IntentRevision = 3
	store.records[a.ID] = r
	store.mu.Unlock()
	for range 7 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// Both the pending suspension and the archive see an absent topology, so
	// neither asks sysbox to destroy nothing.
	if len(runtime.destroyKeys) != 0 {
		t.Fatalf("destroy receipts=%v", runtime.destroyKeys)
	}
	if !store.get(a.ID).CleanupComplete {
		t.Fatal("archive never completed after the absent topology was skipped")
	}
}

func TestRebuildCommitsIntentBeforeTeardownAndRestartsBeforeNewApply(t *testing.T) {
	store, journal, runtime, loop, a := newDurableFlow(t)
	oldName := topologyNameFor(t, a)
	runtime.setStatus(oldName, campaign.TopologyStatus{Name: oldName, Phase: campaign.PhaseFailed})
	for range 4 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if store.get(a.ID).Assignment.Generation != 1 {
		t.Fatal("cleanup started before generation intent committed")
	}
	if len(runtime.applyCallsBounded) != 0 {
		t.Fatal("old instance recreated during teardown")
	}
	restarted := reconcile.NewLoop(store, runtime, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithRuntimeOperations(journal, runtime, runtime).WithApplyOperations(journal, runtime)
	if _, err := restarted.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if store.get(a.ID).Assignment.Generation != 1 {
		t.Fatal("completed rebuild marker was forgotten after metadata deletion")
	}
	if len(runtime.applyCallsBounded) != 0 {
		t.Fatal("generation advance should not also submit apply")
	}
	if _, err := restarted.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runtime.applyCallsBounded) != 1 || runtime.applyCallsBounded[0].Topology == oldName {
		t.Fatal("rebuild applied wrong generation")
	}
}

func TestDurableApplyCommitsReadyWithoutRepeatedSubmission(t *testing.T) {
	store, _, runtime, loop, a := newDurableFlow(t)
	for range 5 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	current := store.get(a.ID).Assignment
	if current.Outcome == nil || *current.Outcome != campaign.OutcomeReady {
		t.Fatal("durable apply did not converge to ready")
	}
	if len(runtime.applyCallsBounded) != 1 {
		t.Fatalf("completed apply resubmitted %d times", len(runtime.applyCallsBounded))
	}
}

func TestVerifiedApplyAssertionFailureDoesNotConsumeRebuildBudget(t *testing.T) {
	store, _, runtime, loop, a := newDurableFlow(t)
	runtime.failApply = true
	for range 2 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	runtime.setStatus(topologyNameFor(t, a), campaign.TopologyStatus{Phase: campaign.PhaseFailed, Conditions: []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse, Message: "assertion failed"}}})
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	current := store.get(a.ID).Assignment
	if current.Generation != 0 || current.Outcome == nil || *current.Outcome != campaign.OutcomeFailed || current.FailureClass != campaign.FailureAssertionFailed {
		t.Fatalf("assertion failure was rebuilt: %+v", current)
	}
}

func TestFailedApplyCleanupChoosesGenerationBeforeSuspension(t *testing.T) {
	for _, tc := range []struct {
		name       string
		generation int
		archived   bool
		intent     reconcile.RuntimeOperationIntent
	}{
		{"reset then suspend", 1, false, reconcile.RuntimeIntentRebuild},
		{"current generation suspend", 0, false, reconcile.RuntimeIntentSuspend},
		{"archive outranks old generation and suspension", 1, true, reconcile.RuntimeIntentArchive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, journal, runtime, loop, a := newDurableFlow(t)
			name := topologyNameFor(t, a)
			old, err := journal.EnsureApply(context.Background(), a.ID, 0, name, 1, a.RuntimeRevision, reconcile.ApplyInputDigest(nil), a.ReadyDeadlineAt)
			if err != nil {
				t.Fatal(err)
			}
			old.Status = reconcile.RuntimeStatusApplyFailed
			old.ExternalRef = "failed-run"
			journal.ops[old.ID] = old
			store.mu.Lock()
			record := store.records[a.ID]
			record.Assignment.Generation = tc.generation
			record.Assignment.IntentRevision = 4
			record.Assignment.SuspendRevision = 3
			record.Assignment.Active = false
			record.SuspendPending = true
			if tc.archived {
				record.CampaignState = campaign.StateArchived
			}
			store.records[a.ID] = record
			store.mu.Unlock()
			if _, err = loop.RunRound(context.Background()); err != nil {
				t.Fatal(err)
			}
			expectedRevision := int64(4)
			if tc.intent == reconcile.RuntimeIntentSuspend {
				expectedRevision = 3
			}
			expectedKey := reconcile.RuntimeOperationKey(a.ID, 0, tc.intent, expectedRevision)
			if len(runtime.destroyKeys) != 1 || runtime.destroyKeys[0] != expectedKey {
				t.Fatalf("cleanup key=%v, want %s", runtime.destroyKeys, expectedKey)
			}
			if len(runtime.applyCallsBounded) != 0 {
				t.Fatal("applied before old cleanup")
			}
		})
	}
}

// The production incident, as the control plane saw it: an environment's
// Apply fails, the control plane moves to the next generation and asks for
// the old one to be destroyed, and that Destroy fails on the worker. Nothing
// used to look at the failed release again, so the contestant waited forever.
func TestFailedCleanupOfAFailedEnvironmentIsRetriedUntilTheNextGenerationIsReady(t *testing.T) {
	store, journal, runtime, loop, a := newDurableFlow(t)
	runtime.failApply = true
	runtime.failDestroys = 2
	oldName := topologyNameFor(t, a)
	rounds := 0
	for ; rounds < 40; rounds++ {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
		if journal.retries == 2 && runtime.failApply {
			// The old generation's cleanup is on its third attempt; let the
			// replacement come up.
			runtime.failApply = false
		}
		if current := store.get(a.ID).Assignment; current.Outcome != nil && *current.Outcome == campaign.OutcomeReady {
			break
		}
	}
	current := store.get(a.ID).Assignment
	if current.Outcome == nil || *current.Outcome != campaign.OutcomeReady {
		t.Fatalf("environment never became ready after %d rounds: generation=%d outcome=%v retries=%d destroys=%v", rounds, current.Generation, current.Outcome, journal.retries, runtime.destroyKeys)
	}
	if current.Generation != 1 {
		t.Fatalf("generation=%d", current.Generation)
	}
	if journal.retries != 2 || len(runtime.destroyKeys) != 3 {
		t.Fatalf("retries=%d destroys=%v", journal.retries, runtime.destroyKeys)
	}
	seen := map[string]bool{}
	for _, key := range runtime.destroyKeys {
		if seen[key] {
			t.Fatalf("a failed request was repeated under its old key: %v", runtime.destroyKeys)
		}
		seen[key] = true
	}
	if unfinished, _ := journal.FindUnfinished(context.Background(), oldName); unfinished != nil {
		t.Fatalf("old generation still holds its topology: %+v", unfinished)
	}
	latest, _ := journal.FindLatest(context.Background(), oldName)
	if latest == nil || latest.Status != reconcile.RuntimeStatusSucceeded || latest.Retry != 2 {
		t.Fatalf("latest=%+v", latest)
	}
}

// An apply the worker refuses as a conflicting payload can never run. It used
// to sit in front of every decision: no rebuild, not even a timeout failure.
func TestBlockedApplyIsRebuiltLikeAnyVerifiedFailure(t *testing.T) {
	store, journal, runtime, loop, a := newDurableFlow(t)
	runtime.conflictApply = true
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	oldName := topologyNameFor(t, a)
	blocked, _ := journal.FindUnfinished(context.Background(), oldName)
	if blocked == nil || blocked.Status != reconcile.RuntimeStatusBlocked {
		t.Fatalf("fixture did not block the apply: %+v", blocked)
	}
	runtime.conflictApply = false
	for range 12 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	current := store.get(a.ID).Assignment
	if current.Generation != 1 || current.Outcome == nil || *current.Outcome != campaign.OutcomeReady {
		t.Fatalf("blocked apply was not replaced: generation=%d outcome=%v", current.Generation, current.Outcome)
	}
	if journal.handoffs != 1 || len(runtime.destroyKeys) != 1 {
		t.Fatalf("the refused generation was not handed to cleanup: handoffs=%d destroys=%v", journal.handoffs, runtime.destroyKeys)
	}
}

func TestArchiveHandsABlockedApplyToCleanup(t *testing.T) {
	store, journal, runtime, loop, a := newDurableFlow(t)
	runtime.conflictApply = true
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	r := store.records[a.ID]
	r.CampaignState = campaign.StateArchived
	r.Assignment.IntentRevision = 2
	store.records[a.ID] = r
	store.mu.Unlock()
	for range 8 {
		if _, err := loop.RunRound(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if !store.get(a.ID).CleanupComplete {
		t.Fatalf("archive never completed behind a blocked apply: handoffs=%d destroys=%v", journal.handoffs, runtime.destroyKeys)
	}
}
