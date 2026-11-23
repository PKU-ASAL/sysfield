package identity

import "testing"

func TestServiceCredentialPermissions(t *testing.T) {
	for _, tc := range []struct {
		name, role, campaign, subject string
		scopes                        []string
		allowed                       bool
	}{
		{"global super admin", "super_admin", "", "catalog", []string{"scenario:read"}, true},
		{"global ordinary admin", "admin", "", "catalog", []string{"scenario:read"}, false},
		{"campaign ordinary admin", "admin", "campaign", "catalog", []string{"scenario:read"}, true},
		{"contestant", "contestant", "campaign", "catalog", []string{"scenario:read"}, false},
		{"unknown scope", "super_admin", "", "catalog", []string{"unknown"}, false},
		{"e2e subject", "super_admin", "", "e2e-runner", []string{"e2e:run"}, true},
		{"wrong e2e subject", "super_admin", "", "catalog", []string{"e2e:run"}, false},
		{"campaign e2e", "super_admin", "campaign", "e2e-runner", []string{"e2e:run"}, false},
		{"empty scope", "super_admin", "", "catalog", nil, false},
		{"bounded scoring", "admin", "campaign", "analysis", []string{"scoring:adjustment:write"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateServiceCredential(tc.role, tc.subject, Bounds{CampaignID: tc.campaign}, tc.scopes)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
	for _, b := range []Bounds{{TeamID: "team"}, {AssignmentID: "assignment"}, {Generation: 1}} {
		if ValidateServiceCredential("super_admin", "catalog", b, []string{"scenario:read"}) == nil {
			t.Fatalf("unsupported bounds accepted: %+v", b)
		}
	}
}

func TestTeamServiceCredentialOnlyAllowsScoring(t *testing.T) {
	scoring := "scoring:adjustment:write"
	team := Bounds{CampaignID: "campaign", TeamID: "blue"}
	if err := ValidateServiceCredential("admin", "publisher", team, []string{scoring}); err != nil {
		t.Fatal(err)
	}
	for _, scopes := range [][]string{{"analysis:observations:read"}, {"scenario:read"}, {scoring, "scenario:read"}, {scoring, scoring}} {
		if ValidateServiceCredential("super_admin", "publisher", team, scopes) == nil {
			t.Fatalf("accepted scopes %v", scopes)
		}
	}
	team.CampaignID = ""
	if ValidateServiceCredential("super_admin", "publisher", team, []string{scoring}) == nil {
		t.Fatal("team bound accepted without campaign")
	}
}

func TestAnalysisCredentialRequiresCampaign(t *testing.T) {
	if err := ValidateServiceCredential("admin", "analysis", Bounds{CampaignID: "c"}, []string{"analysis:observations:read"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateServiceCredential("super_admin", "analysis", Bounds{}, []string{"analysis:observations:read"}); err == nil {
		t.Fatal("global analysis accepted")
	}
}

func TestScoringReadCredentialIsCampaignWideOnly(t *testing.T) {
	read := []string{"scoring:read"}
	if err := ValidateServiceCredential("admin", "scorer", Bounds{CampaignID: "c"}, read); err != nil {
		t.Fatal(err)
	}
	if err := ValidateServiceCredential("admin", "scorer", Bounds{CampaignID: "c"}, []string{"scoring:read", "scoring:adjustment:write"}); err != nil {
		t.Fatal(err)
	}
	for name, bounds := range map[string]Bounds{
		"global": {}, "team": {CampaignID: "c", TeamID: "t"},
		"assignment": {CampaignID: "c", AssignmentID: "a"}, "generation": {CampaignID: "c", Generation: 1},
	} {
		if ValidateServiceCredential("super_admin", "scorer", bounds, read) == nil {
			t.Fatalf("%s-bound scoring:read accepted", name)
		}
	}
	if ValidateServiceCredential("contestant", "scorer", Bounds{CampaignID: "c"}, read) == nil {
		t.Fatal("contestant issued scoring:read")
	}
}
