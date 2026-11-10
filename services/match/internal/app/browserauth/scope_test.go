package browserauth

import "testing"

func TestSessionScopeCannotExpand(t *testing.T) {
	s := Session{ScopeCampaignID: "c1", ScopeTeamID: "t1"}
	if !s.AllowsMembership("c1", "t1") || s.AllowsMembership("c1", "t2") || s.AllowsMembership("c2", "t1") {
		t.Fatal("team login scope expanded")
	}
	if !(Session{}).AllowsMembership("c2", "t2") {
		t.Fatal("account session unexpectedly restricted")
	}
}
