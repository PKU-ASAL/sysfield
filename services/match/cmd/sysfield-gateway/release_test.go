package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/stretchr/testify/require"
)

func TestReleaseRecheckedForExistingBlueSession(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer upstream.Close()
	reader := &fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a"}, Release: release.Evaluate(release.Auto, true, nil)}}
	h, err := newHandler(authentication.Authenticator{Sessions: fakeSessions{}}, reader, upstream.URL, upstream.URL, testCursorKey)
	require.NoError(t, err)
	require.Equal(t, 200, doRequest(h, "GET", "/v1/assignments/asg-1/observations", "campaign-1/team-a").Code)
	reader.assignment.Release = release.Evaluate(release.ForceClosed, true, nil)
	for _, suffix := range []string{"", "/stream", "/export?cursor=old"} {
		response := doRequest(h, "GET", "/v1/assignments/asg-1/observations"+suffix, "campaign-1/team-a")
		require.Equal(t, 403, response.Code)
		require.Contains(t, response.Body.String(), "管理员已统一关闭")
	}
}
