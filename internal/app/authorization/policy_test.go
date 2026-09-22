package authorization

import (
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"testing"
)

func TestAssignmentPolicy(t *testing.T) {
	resource := Resource{CampaignID: "c", TeamID: "t", AssignmentID: "a", Generation: 2}
	base := identity.Principal{Kind: identity.Team, SubjectID: "t", CampaignID: "c", TeamID: "t"}
	for _, tc := range []struct {
		name    string
		p       identity.Principal
		action  string
		allowed bool
	}{
		{"anonymous", identity.Principal{}, FlagSubmit, false},
		{"own team", base, FlagSubmit, true},
		{"other team", identity.Principal{Kind: identity.Team, SubjectID: "other", CampaignID: "c", TeamID: "other"}, FlagSubmit, false},
		{"limited token", withGrant(base, []string{FlagSubmit}, "a", 2), FlagSubmit, true},
		{"wrong scope", withGrant(base, []string{EnvironmentRead}, "a", 2), FlagSubmit, false},
		{"wrong assignment", withGrant(base, []string{FlagSubmit}, "b", 2), FlagSubmit, false},
		{"old generation", withGrant(base, []string{FlagSubmit}, "a", 1), FlagSubmit, false},
		{"empty token grants", withGrant(base, nil, "a", 2), FlagSubmit, false},
		{"admin cannot escalate limited token", withGrant(identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, []string{EnvironmentRead}, "a", 2), FlagSubmit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Check(tc.p, tc.action, resource) == nil; got != tc.allowed {
				t.Fatalf("allowed=%v want %v", got, tc.allowed)
			}
		})
	}
}

func TestServiceRequiresExplicitScope(t *testing.T) {
	p := identity.Principal{Kind: identity.Service, SubjectID: "sampler", TokenID: "internal:sampler", Scopes: []string{"scenario:read"}}
	if err := Check(p, ScenarioRead, Resource{}); err != nil {
		t.Fatal(err)
	}
	if err := Check(p, PlatformManage, Resource{}); err == nil {
		t.Fatal("service token escalated to platform management")
	}
}
func withGrant(p identity.Principal, scopes []string, assignment string, generation int) identity.Principal {
	p.TokenID = "token"
	p.Scopes = scopes
	p.Bounds = identity.Bounds{CampaignID: "c", TeamID: "t", AssignmentID: assignment, Generation: generation}
	return p
}
