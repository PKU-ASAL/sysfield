package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type visibilityCatalog struct {
	scenarioReader
	metadata map[string]string
}

func (c visibilityCatalog) GetScenario(context.Context, string) (scenario.Revision, []campaign.FlagSpec, error) {
	return scenario.Revision{Metadata: c.metadata}, nil, nil
}
func fullVisibilityCatalog() visibilityCatalog {
	return visibilityCatalog{metadata: map[string]string{"contestant_view": "full", "contestant_observation": "assignment"}}
}
func TestObservationVisibilityGuard(t *testing.T) {
	for _, obs := range []string{"assignment", "admin-only", "legacy", ""} {
		for _, admin := range []bool{false, true} {
			s := &Server{
				scenarios:   visibilityCatalog{metadata: map[string]string{"contestant_view": "full", "contestant_observation": obs}},
				assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red"}}},
				matches:     matchReaderStub{groups: []matches.Match{{ID: "m", RedTeamID: "red", BlueTeamID: "blue", Environments: []matches.Environment{{AssignmentID: "a"}}}}},
			}
			for _, action := range []string{authorization.ObservationsRead, authorization.ObservationsExport} {
				p := identity.Principal{Kind: identity.User, SubjectID: "blue", TeamID: "blue", CampaignID: "c"}
				if admin {
					p.Role = "admin"
				}
				r := httptest.NewRequest("GET", "/", nil)
				r.SetPathValue("assignment_id", "a")
				r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
				w := httptest.NewRecorder()
				s.requireAssignment(action, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })(w, r)
				want := 204
				if obs == "legacy" || obs == "" {
					want = 503
				} else if obs == "admin-only" && !admin {
					want = 403
				}
				if w.Code != want {
					t.Errorf("policy=%q admin=%v action=%s got=%d want=%d", obs, admin, action, w.Code, want)
				}
			}
		}
	}
}

func TestAssignmentVisibilityProjection(t *testing.T) {
	for _, view := range []string{"full", "entry-only", "typo", ""} {
		for _, admin := range []bool{false, true} {
			s := &Server{scenarios: visibilityCatalog{metadata: map[string]string{"contestant_view": view, "contestant_observation": "assignment", "contestant_entry_nodes": "edge"}}, assignments: assignmentStub{}, observer: inventoryObserver{status: &campaign.TopologyStatus{Nodes: []campaign.Node{{Name: "edge", Address: "10.0.0.2"}, {Name: "internal-node", Address: "10.0.0.3"}}}}}
			r := httptest.NewRequest("GET", "/", nil)
			p := identity.Principal{Kind: identity.User, SubjectID: "u"}
			if admin {
				p.Role = "admin"
			}
			ctx := authentication.WithPrincipal(r.Context(), p)
			ctx = context.WithValue(ctx, assignmentRowKey{}, assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "revision", Active: true}})
			r = r.WithContext(ctx)
			w := httptest.NewRecorder()
			s.handleGetAssignment(w, r)
			if view == "typo" || view == "" {
				if w.Code != 503 {
					t.Errorf("invalid view %q status=%d", view, w.Code)
				}
				continue
			}
			if w.Code != 200 {
				t.Fatalf("%s %d %s", view, w.Code, w.Body.String())
			}
			hidden := view == "entry-only" && !admin
			if strings.Contains(w.Body.String(), "internal-node") == hidden {
				t.Errorf("view=%s admin=%v unexpected topology %s", view, admin, w.Body.String())
			}
		}
	}
}
