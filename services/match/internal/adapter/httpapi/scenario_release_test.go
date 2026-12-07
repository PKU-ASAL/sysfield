package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/stretchr/testify/require"
)

type releaseAssignments struct{ assignmentStub }

func (s releaseAssignments) ListAssignmentsForTeam(context.Context, string, string) ([]assignmentquery.Assignment, error) {
	return []assignmentquery.Assignment{s.row}, nil
}

type releaseCampaign struct{ campaignquery.Reader }

func (releaseCampaign) GetCampaignDetail(context.Context, string) (campaignquery.Detail, error) {
	return campaignquery.Detail{Scenarios: []campaignquery.Scenario{{RevisionID: "revision"}}}, nil
}
func TestReleaseBlocksAssignmentAndLegacyRevisionReads(t *testing.T) {
	row := assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "assignment", CampaignID: "campaign", RedTeamID: "red", ScenarioRevisionID: "revision"}, Release: release.Evaluate(release.ForceClosed, true, nil)}
	s := Server{assignments: releaseAssignments{assignmentStub{row: row}}, campaigns: releaseCampaign{}}
	p := identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "campaign", TeamID: "red"}
	for _, path := range []string{"assignment", "legacy"} {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.SetPathValue("assignment_id", "assignment")
			req.SetPathValue("revision_id", "revision")
			req = req.WithContext(authentication.WithPrincipal(req.Context(), p))
			w := httptest.NewRecorder()
			called := false
			next := func(http.ResponseWriter, *http.Request) { called = true }
			if path == "legacy" {
				s.requireScenario(next)(w, req)
			} else {
				s.requireAssignment(authorization.EnvironmentRead, next)(w, req)
			}
			require.False(t, called)
			require.Equal(t, 409, w.Code)
			require.Contains(t, w.Body.String(), "force_closed")
		})
	}
}
func TestFirstLoginWithAllScenariosClosedStillSucceeds(t *testing.T) {
	a := assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "closed", RedTeamID: "red"}, Release: release.Evaluate(release.ForceClosed, true, nil)}
	activator := &activationStub{}
	s := Server{assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{a}}, activator: activator}
	require.NoError(t, s.activateInitialEnvironments(t.Context(), "campaign", "red", identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "campaign", TeamID: "red"}))
	require.Empty(t, activator.id)
}

type disclosureCatalog struct {
	scenarioReader
	emptyLevel string
}

func (c disclosureCatalog) GetScenario(context.Context, string) (scenario.Revision, []campaign.FlagSpec, error) {
	metadata := map[string]string{
		"name": "Challenge", "description": "Shared description",
		"task_low": "Low task", "task_mid": "Mid task", "task_high": "High task",
	}
	if c.emptyLevel != "" {
		metadata["task_"+c.emptyLevel] = ""
	}
	return scenario.Revision{RevisionID: "revision", Metadata: metadata}, []campaign.FlagSpec{{Name: "flag", Node: "private-node", Value: 100}}, nil
}

type disclosureCampaign struct {
	campaignquery.Reader
	level string
	err   error
}

func (c disclosureCampaign) GetCampaignDetail(context.Context, string) (campaignquery.Detail, error) {
	return campaignquery.Detail{Campaign: campaign.Campaign{ID: "campaign", Disclosure: c.level}, Scenarios: []campaignquery.Scenario{{RevisionID: "revision"}}}, c.err
}

func TestScenarioResponsesSelectOnlyCampaignDisclosure(t *testing.T) {
	principals := map[string]identity.Principal{
		"team":    {Kind: identity.Team, SubjectID: "red", CampaignID: "campaign", TeamID: "red"},
		"browser": {Kind: identity.User, SubjectID: "user", CampaignID: "campaign", TeamID: "red"},
		"admin":   {Kind: identity.User, SubjectID: "admin", Role: "admin"},
		"service": {Kind: identity.Service, SubjectID: "reader", TokenID: "service-token", Scopes: []string{authorization.ScenarioRead}},
	}
	for _, level := range []string{"low", "mid", "high", "", "invalid"} {
		for role, principal := range principals {
			for _, route := range []string{"assignment", "revision"} {
				// Services read the revision catalog; they do not hold contestant seats.
				if role == "service" && route == "assignment" {
					continue
				}
				t.Run(level+"/"+role+"/"+route, func(t *testing.T) {
					row := assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "assignment", CampaignID: "campaign", RedTeamID: "red", ScenarioRevisionID: "revision"}, Release: release.Evaluate(release.Auto, true, nil)}
					server := &Server{assignments: releaseAssignments{assignmentStub{row: row}}, campaigns: disclosureCampaign{level: level}, scenarios: disclosureCatalog{}}
					path := "/v1/scenarios/revision"
					if route == "assignment" {
						path = "/v1/contestant/assignments/assignment/scenario"
					}
					req := httptest.NewRequest("GET", path, nil)
					req.SetPathValue("assignment_id", "assignment")
					req.SetPathValue("revision_id", "revision")
					req = req.WithContext(authentication.WithPrincipal(req.Context(), principal))
					w := httptest.NewRecorder()
					if route == "assignment" {
						server.requireAssignment(authorization.EnvironmentRead, server.handleAssignmentScenario)(w, req)
					} else {
						server.requireScenario(server.handleGetScenario)(w, req)
					}
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					var out scenarioDetail
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
					require.Equal(t, "Shared description", out.Description)
					all := role == "admin" || role == "service"
					for selected, pair := range map[string][2]string{"low": {out.TaskLow, "Low task"}, "mid": {out.TaskMid, "Mid task"}, "high": {out.TaskHigh, "High task"}} {
						if all || level == selected {
							require.Equal(t, pair[1], pair[0])
						} else {
							require.Empty(t, pair[0], "undisclosed %s text leaked", selected)
						}
					}
					if all {
						require.Len(t, out.Flags, 1)
					} else {
						require.Empty(t, out.Flags)
						require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
					}
				})
			}
		}
	}
}

func TestScenarioDisclosureDoesNotLeakWhenCampaignReadFails(t *testing.T) {
	server := &Server{scenarios: disclosureCatalog{}, campaigns: disclosureCampaign{err: errors.New("campaign read unavailable")}}
	req := httptest.NewRequest("GET", "/v1/scenarios/revision", nil)
	req.SetPathValue("revision_id", "revision")
	req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.Team, CampaignID: "campaign", TeamID: "red"}))
	w := httptest.NewRecorder()
	server.handleGetScenario(w, req)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	for _, text := range []string{"Low task", "Mid task", "High task", "private-node"} {
		require.NotContains(t, w.Body.String(), text)
	}
}

func TestScenarioEmptyDisclosureFallsBackToLow(t *testing.T) {
	for _, level := range []string{"mid", "high"} {
		for _, route := range []string{"assignment", "revision"} {
			t.Run(level+"/"+route, func(t *testing.T) {
				row := assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "assignment", CampaignID: "campaign", RedTeamID: "red", ScenarioRevisionID: "revision"}, Release: release.Evaluate(release.Auto, true, nil)}
				server := &Server{assignments: releaseAssignments{assignmentStub{row: row}}, campaigns: disclosureCampaign{level: level}, scenarios: disclosureCatalog{emptyLevel: level}}
				req := httptest.NewRequest("GET", "/", nil)
				req.SetPathValue("assignment_id", "assignment")
				req.SetPathValue("revision_id", "revision")
				req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "campaign", TeamID: "red"}))
				w := httptest.NewRecorder()
				if route == "assignment" {
					server.requireAssignment(authorization.EnvironmentRead, server.handleAssignmentScenario)(w, req)
				} else {
					server.requireScenario(server.handleGetScenario)(w, req)
				}
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var out scenarioDetail
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
				require.Equal(t, "Low task", out.TaskLow)
				require.Empty(t, out.TaskMid)
				require.Empty(t, out.TaskHigh)
				require.Empty(t, out.Flags)
			})
		}
	}
}
