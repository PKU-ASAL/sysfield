package reconcile_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestMissingJournalCannotFallBackToUntrackedApply(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})
	box := newFakeSysbox()
	loop := reconcile.NewLoop(store, box, newFakeClock(loopNow), nil)
	_, err := loop.RunRound(t.Context())
	require.Error(t, err, "missing durable dependencies must fail before resource I/O")
	require.Empty(t, box.applyCalls)
}
