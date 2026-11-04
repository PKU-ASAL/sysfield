package reconcile

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"testing"
)

func TestSharedSchedulerAdmissionKeepsIndependentSlot(t *testing.T) {
	active := map[coordination.ParticipantScope]bool{{CampaignID: "c", TeamIDs: [2]string{"a", "b"}}: true}
	waiting := []coordination.ParticipantScope{{CampaignID: "c", TeamIDs: [2]string{"b", "c"}}, {CampaignID: "c", TeamIDs: [2]string{"d", "e"}}}
	if got := nextScopeIndex(waiting, active); got != 1 {
		t.Fatalf("got index %d, want independent scope index 1", got)
	}
	waiting = append(waiting, coordination.ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"c", "f"}})
	delete(active, coordination.ParticipantScope{CampaignID: "c", TeamIDs: [2]string{"a", "b"}})
	if got := nextScopeIndex(waiting, active); got != 0 {
		t.Fatalf("FIFO conflict waiter skipped: %d", got)
	}
}
