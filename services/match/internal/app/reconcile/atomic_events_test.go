package reconcile_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type boundedCommitStore struct{ *fakeAssignmentStore }

func (s *boundedCommitStore) CommitReady(ctx context.Context, id string, version int64, event reconcile.Event) (bool, error) {
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 10*time.Second {
		return false, fmt.Errorf("terminal commit requires bounded context")
	}
	return s.fakeAssignmentStore.CommitReady(ctx, id, version, event)
}
func TestTerminalCommitHasBoundedContext(t *testing.T) {
	a := testAssignment("bounded", 0, loopNow.Add(time.Hour))
	store := &boundedCommitStore{newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})}
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, a)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	_, err := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil).RunRound(context.Background())
	require.NoError(t, err)
}

type failingDestroy struct{ *fakeSysbox }

func (s *failingDestroy) SubmitDestroy(context.Context, reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	return reconcile.OperationReceipt{}, fmt.Errorf("runtime unavailable")
}

func TestRebuildClaimEventSurvivesRuntimeFailure(t *testing.T) {
	a := testAssignment("rebuild", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, RebuildBudget: 2})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, a)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseFailed})
	standalone := &fakeEventAppender{}
	loop := newTestLoop(store, &failingDestroy{sysbox}, standalone, newFakeClock(loopNow), nil)
	runRounds(t, loop, 1)
	_, err := loop.RunRound(context.Background())
	require.ErrorContains(t, err, "runtime unavailable")
	require.Equal(t, 1, store.get(a.ID).Assignment.Generation)
	events := store.allEvents()
	require.Len(t, events, 1)
	require.Equal(t, "rebuild", events[0].Reason)
	require.Equal(t, "claimed generation 1 for rebuild", events[0].Message)
	require.Empty(t, standalone.all(), "lifecycle event belongs to the atomic commit")
}
