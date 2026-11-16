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
		{"unimplemented scoring", "admin", "campaign", "analysis", []string{"scoring:adjustment:write"}, false},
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

func TestAnalysisCredentialRequiresCampaign(t *testing.T) {
	if err := ValidateServiceCredential("admin", "analysis", Bounds{CampaignID: "c"}, []string{"analysis:observations:read"}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateServiceCredential("super_admin", "analysis", Bounds{}, []string{"analysis:observations:read"}); err == nil {
		t.Fatal("global analysis accepted")
	}
}
