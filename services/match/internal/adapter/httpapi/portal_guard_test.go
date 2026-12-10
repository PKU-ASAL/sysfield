package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func portalPrincipal(mutate func(*identity.Principal)) identity.Principal {
	p := identity.Principal{
		Kind:       identity.Team,
		SubjectID:  "team",
		TokenID:    "portal",
		Scopes:     append([]string(nil), authorization.ContestantPortalScopes...),
		CampaignID: "c",
		TeamID:     "team",
		Bounds:     identity.Bounds{CampaignID: "c", TeamID: "team"},
	}
	mutate(&p)
	return p
}

func TestRequirePortalAcceptsBrowserSessionOrScopedPortalCredential(t *testing.T) {
	for _, tc := range []struct {
		name   string
		p      identity.Principal
		action string
		want   int
	}{
		{
			name:   "browser session",
			p:      identity.Principal{Kind: identity.User, SubjectID: "u", CampaignID: "c", TeamID: "team"},
			action: authorization.AccessDownload,
			want:   http.StatusNoContent,
		},
		{
			name:   "portal credential",
			p:      portalPrincipal(func(*identity.Principal) {}),
			action: authorization.AccessDownload,
			want:   http.StatusNoContent,
		},
		{
			name:   "portal credential without the action scope",
			p:      portalPrincipal(func(p *identity.Principal) { p.Scopes = []string{authorization.PortalRead} }),
			action: authorization.AccessDownload,
			want:   http.StatusForbidden,
		},
		{
			name:   "portal credential for another campaign",
			p:      portalPrincipal(func(p *identity.Principal) { p.Bounds.CampaignID = "other" }),
			action: authorization.AccessDownload,
			want:   http.StatusForbidden,
		},
		{
			name:   "portal credential for another team",
			p:      portalPrincipal(func(p *identity.Principal) { p.Bounds.TeamID = "other" }),
			action: authorization.EnvironmentActivate,
			want:   http.StatusForbidden,
		},
		{
			name:   "anonymous",
			p:      identity.Principal{},
			action: authorization.AccessDownload,
			want:   http.StatusForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			served := false
			guard := (&Server{}).requirePortal(tc.action, func(w http.ResponseWriter, _ *http.Request) {
				served = true
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodGet, "/v1/contestant/me", nil)
			req = req.WithContext(authentication.WithPrincipal(req.Context(), tc.p))
			rec := httptest.NewRecorder()
			guard(rec, req)
			require.Equal(t, tc.want, rec.Code)
			require.Equal(t, tc.want == http.StatusNoContent, served)
		})
	}
}
