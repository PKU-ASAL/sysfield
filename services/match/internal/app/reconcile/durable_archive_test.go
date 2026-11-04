package reconcile

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"testing"
)

type archiveOps struct {
	RuntimeOperationStore
	ops          map[string]RuntimeOperation
	ensureCalls  int
	lastRevision int64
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
	return op, nil
}
func (s *archiveOps) Transition(_ context.Context, op RuntimeOperation, to RuntimeOperationStatus, ref, msg string) error {
	op.Status = to
	op.ExternalRef = ref
	s.ops[op.ID] = op
	return nil
}
func (s *archiveOps) RecordRetry(context.Context, RuntimeOperation, string) error { return nil }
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
	l := (&Loop{}).WithRuntimeOperations(store, runtime, &cleanupRecovery{})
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
