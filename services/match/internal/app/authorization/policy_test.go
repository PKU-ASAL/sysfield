package authorization

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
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

func TestContestantPortalCredentialScopes(t *testing.T) {
	base := identity.Principal{Kind: identity.Team, SubjectID: "t", CampaignID: "c", TeamID: "t"}
	portal := func(mutate func(*identity.Principal)) identity.Principal {
		p := base
		p.TokenID = "portal"
		p.Scopes = append([]string(nil), ContestantPortalScopes...)
		p.Bounds = identity.Bounds{CampaignID: "c", TeamID: "t"}
		mutate(&p)
		return p
	}
	resource := Resource{CampaignID: "c", TeamID: "t", AssignmentID: "a", Generation: 2}
	for _, action := range ContestantPortalScopes {
		if err := Check(portal(func(*identity.Principal) {}), action, resource); err != nil {
			t.Fatalf("%s denied: %v", action, err)
		}
	}
	for _, tc := range []struct {
		name   string
		p      identity.Principal
		action string
	}{
		{"another campaign", portal(func(p *identity.Principal) { p.Bounds.CampaignID = "other" }), PortalRead},
		{"another team", portal(func(p *identity.Principal) { p.Bounds.TeamID = "other" }), EnvironmentActivate},
		{"missing scope", portal(func(p *identity.Principal) { p.Scopes = []string{PortalRead} }), EnvironmentActivate},
		{"credential minting", portal(func(*identity.Principal) {}), CredentialsManage},
	} {
		if err := Check(tc.p, tc.action, resource); err == nil {
			t.Fatalf("%s: allowed", tc.name)
		}
	}
}

func TestContestantPortalScopeSetIsExact(t *testing.T) {
	if !ValidContestantPortalScopes(append([]string(nil), ContestantPortalScopes...)) {
		t.Fatal("canonical set rejected")
	}
	if ValidContestantPortalScopes([]string{PortalRead, EnvironmentActivate}) {
		t.Fatal("partial set accepted")
	}
	if ValidContestantPortalScopes(append(append([]string(nil), ContestantPortalScopes...), PortalRead)) {
		t.Fatal("duplicate accepted")
	}
	if ValidContestantPortalScopes(append(append([]string(nil), ContestantPortalScopes...), "platform:manage")) {
		t.Fatal("unknown scope accepted")
	}
}

func portalPrincipal(mutate func(*identity.Principal)) identity.Principal {
	p := identity.Principal{
		Kind:       identity.Team,
		SubjectID:  "t",
		CampaignID: "c",
		TeamID:     "t",
		TokenID:    "portal",
		Scopes:     append([]string(nil), ContestantPortalScopes...),
		Bounds:     identity.Bounds{CampaignID: "c", TeamID: "t"},
	}
	mutate(&p)
	return p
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

func TestE2ERunnerScopeIsBoundToE2ECampaigns(t *testing.T) {
	runner := identity.Principal{Kind: identity.Service, SubjectID: "e2e-runner", TokenID: "runner-token", Scopes: []string{E2ERun}}
	if err := Check(runner, E2ERun, Resource{CampaignID: "e2e-run-1"}); err != nil {
		t.Fatalf("e2e runner rejected: %v", err)
	}
	if err := Check(runner, ScenarioRead, Resource{}); err == nil {
		t.Fatal("e2e runner may read scenario details")
	}
	if err := Check(runner, E2ERun, Resource{CampaignID: "ordinary-1"}); err == nil {
		t.Fatal("e2e runner may operate a non-e2e campaign")
	}
	other := runner
	other.SubjectID = "other-service"
	if err := Check(other, E2ERun, Resource{CampaignID: "e2e-run-1"}); err == nil {
		t.Fatal("arbitrary service may use e2e scope")
	}
}

func withGrant(p identity.Principal, scopes []string, assignment string, generation int) identity.Principal {
	p.TokenID = "token"
	p.Scopes = scopes
	p.Bounds = identity.Bounds{CampaignID: "c", TeamID: "t", AssignmentID: assignment, Generation: generation}
	return p
}

func TestCampaignAnalysisReadIsExplicitAndBounded(t *testing.T) {
	p := identity.Principal{Kind: identity.Service, SubjectID: "analysis", TokenID: "credential", Scopes: []string{"analysis:observations:read"}, Bounds: identity.Bounds{CampaignID: "c"}}
	if !CanAnalyzeObservations(p, "c") {
		t.Fatal("matching service denied")
	}
	if CanAnalyzeObservations(p, "other") {
		t.Fatal("cross campaign allowed")
	}
	p.Bounds.CampaignID = ""
	if CanAnalyzeObservations(p, "c") {
		t.Fatal("global analysis allowed")
	}
	p.Bounds.CampaignID = "c"
	p.Kind = identity.User
	if CanAnalyzeObservations(p, "c") {
		t.Fatal("browser analysis allowed")
	}
	p.Kind = identity.Service
	p.Scopes = []string{"observations:read"}
	if CanAnalyzeObservations(p, "c") {
		t.Fatal("blue scope promoted")
	}
}

func service(scopes []string, b identity.Bounds) identity.Principal {
	return identity.Principal{Kind: identity.Service, SubjectID: "svc", TokenID: "credential", Scopes: scopes, Bounds: b}
}

func TestBScoreReadMatrix(t *testing.T) {
	campaignWide := identity.Bounds{CampaignID: "c"}
	team := identity.Bounds{CampaignID: "c", TeamID: "blue"}
	admin := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}
	adminToken := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin", TokenID: "t", Scopes: []string{"scoring:read"}}
	teamSession := identity.Principal{Kind: identity.Team, SubjectID: "team", CampaignID: "c", TeamID: "blue"}
	for _, tc := range []struct {
		name     string
		p        identity.Principal
		targets  bool
		blue     string
		snapshot bool
		runtime  bool
	}{
		{"admin session", admin, true, "", true, true},
		{"admin token is not a session", adminToken, false, "", false, false},
		{"scoring:read same campaign", service([]string{"scoring:read"}, campaignWide), true, "", true, true},
		{"scoring:read and write", service([]string{"scoring:read", "scoring:adjustment:write"}, campaignWide), true, "", true, true},
		{"scoring:read team bound", service([]string{"scoring:read"}, team), false, "", false, false},
		{"analysis only", service([]string{"analysis:observations:read"}, campaignWide), false, "", false, false},
		{"campaign write only", service([]string{"scoring:adjustment:write"}, campaignWide), false, "", false, false},
		{"team write own seat", service([]string{"scoring:adjustment:write"}, team), true, "blue", false, false},
		{"team session", teamSession, false, "", true, false},
		{"portal credential", portalPrincipal(func(*identity.Principal) {}), false, "", true, false},
		{"no principal", identity.Principal{}, false, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, blue := CanReadBScoreTargets(tc.p, "c")
			if ok != tc.targets || blue != tc.blue {
				t.Fatalf("targets=%v/%q want %v/%q", ok, blue, tc.targets, tc.blue)
			}
			if got := CanReadBScoreSnapshot(tc.p, "c"); got != tc.snapshot {
				t.Fatalf("snapshot=%v want %v", got, tc.snapshot)
			}
			if got := CanReadRuntime(tc.p, "c"); got != tc.runtime {
				t.Fatalf("runtime=%v want %v", got, tc.runtime)
			}
		})
	}
	reader := service([]string{"scoring:read"}, campaignWide)
	if ok, _ := CanReadBScoreTargets(reader, "other"); ok || CanReadBScoreSnapshot(reader, "other") || CanReadRuntime(reader, "other") {
		t.Fatal("scoring:read crossed a campaign")
	}
}
