package main

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

type analysisTokens struct {
	p       identity.Principal
	revoked bool
}

func (a *analysisTokens) Authenticate(context.Context, string) (identity.Principal, error) {
	if a.revoked {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	return a.p, nil
}
func TestAnalysisReadRetiredEnvironmentAndRevocation(t *testing.T) {
	tokens := &analysisTokens{p: identity.Principal{Kind: identity.Service, SubjectID: "analysis", TokenID: "t", Bounds: identity.Bounds{CampaignID: "c"}, Scopes: []string{"analysis:observations:read"}}}
	reader := restrictedReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red", Retired: true}}}}
	h := &handler{auth: authentication.Authenticator{Tokens: tokens}, reader: reader, matches: reader}
	check := func() bool {
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer token")
		r.SetPathValue("assignment_id", "a")
		_, _, ok := h.authorizeAction(httptest.NewRecorder(), r, authorization.ObservationsExport)
		return ok
	}
	require.True(t, check())
	tokens.p.Bounds.CampaignID = "other"
	require.False(t, check())
	tokens.p.Bounds.CampaignID = "c"
	tokens.p.Scopes = []string{"observations:export"}
	require.False(t, check())
	tokens.p.Scopes = []string{"analysis:observations:read"}
	tokens.revoked = true
	require.False(t, check())
}
