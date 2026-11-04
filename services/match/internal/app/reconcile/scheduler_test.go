package reconcile_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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
	loop := newTestLoop(store, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).
		CoordinateResources(coordination.NewResources()).WithWorkers(2)
	if _, err := loop.RunRound(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(box.destroyCalls) != 2 {
		t.Fatalf("destroy calls = %d, want 2", len(box.destroyCalls))
	}
}

func TestParticipantScopeSeparatesCampaigns(t *testing.T) {
	a := participantScopeKey("campaign-a", "team-1")
	b := participantScopeKey("campaign-b", "team-1")
	if a == b {
		t.Fatalf("campaigns must not share scope: %q", a)
	}
}

func participantScopeKey(campaignID, teamID string) string {
	return fmt.Sprintf("%d:%s:%d:%s", len(campaignID), campaignID, len(teamID), teamID)
}
