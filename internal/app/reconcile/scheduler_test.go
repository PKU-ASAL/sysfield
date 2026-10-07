package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestRoundRunsIndependentTeamsConcurrently(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	a.TeamID = "team-a"
	a.Active = false
	b := testAssignment("b", 0, loopNow.Add(time.Hour))
	b.TeamID = "team-b"
	b.Active = false
	store := newFakeAssignmentStore(
		reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, SuspendPending: true},
		reconcile.AssignmentRecord{Assignment: b, CampaignState: campaign.StateOpen, SuspendPending: true},
	)
	box := newFakeSysbox()
	for _, x := range []struct{ a campaign.Assignment }{{a}, {b}} {
		box.setStatus(topologyNameFor(t, x.a), campaign.TopologyStatus{Name: topologyNameFor(t, x.a), Phase: campaign.PhaseReady})
	}
	loop := reconcile.NewLoop(store, box, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).
		CoordinateWith(coordination.NewKeyed()).WithWorkers(2)
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(box.destroyCalls) != 2 {
		t.Fatalf("destroy calls = %d, want 2", len(box.destroyCalls))
	}
}

func TestTeamScopeSeparatesCampaigns(t *testing.T) {
	a := reconcile.TeamScopeKey("campaign-a", "team-1")
	b := reconcile.TeamScopeKey("campaign-b", "team-1")
	if a == b {
		t.Fatalf("campaigns must not share scope: %q", a)
	}
}
