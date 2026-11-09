package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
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
