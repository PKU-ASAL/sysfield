package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func TestGrafanaNativeQueriesRequireSessionOriginAndMatch(t *testing.T) {
	calls := 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		require.Equal(t, "7", r.Header.Get("X-Grafana-Org-Id"))
		require.NotEmpty(t, r.Header.Get("X-WEBAUTH-USER"))
		require.Empty(t, r.Header.Get("X-Scope-OrgID"))
		if r.URL.Query().Has("orgId") {
			require.Equal(t, []string{"7"}, r.URL.Query()["orgId"])
		}
		w.WriteHeader(204)
	}))
	defer up.Close()
	target, _ := url.Parse(up.URL)
	reader := &retirementReader{}
	h := &handler{auth: authentication.Authenticator{Sessions: grafanaAdminSessions{}, Origin: "https://example.test"}, reader: reader, matches: reader, grafanaAdmin: &retirementProvisioner{}, grafanaProxy: httputil.NewSingleHostReverseProxy(target)}
	cases := []struct {
		name, method, path, origin, site, content, cookie string
		want                                              int
	}{
		{"native query", "POST", "/grafana/api/ds/query", "https://example.test", "same-origin", "application/json", "admin-session", 204},
		{"stale org URL", "POST", "/grafana/api/ds/query?orgId=999&orgId=8", "https://example.test", "same-origin", "application/json", "admin-session", 204},
		{"native metrics", "POST", "/grafana/api/frontend-metrics", "https://example.test", "same-origin", "application/json; charset=UTF-8", "admin-session", 204},
		{"missing session", "POST", "/grafana/api/ds/query", "https://example.test", "same-origin", "application/json", "", 401},
		{"untrusted origin", "POST", "/grafana/api/ds/query", "https://evil.test", "cross-site", "application/json", "admin-session", 403},
		{"missing origin", "POST", "/grafana/api/ds/query", "", "", "application/json", "admin-session", 403},
		{"cross-site metadata", "POST", "/grafana/api/ds/query", "https://example.test", "cross-site", "application/json", "admin-session", 403},
		{"form submission", "POST", "/grafana/api/ds/query", "https://example.test", "same-origin", "application/x-www-form-urlencoded", "admin-session", 403},
		{"write not allowed", "POST", "/grafana/api/datasources", "https://example.test", "same-origin", "application/json", "admin-session", 405},
		{"method not allowed", "DELETE", "/grafana/api/ds/query", "https://example.test", "same-origin", "application/json", "admin-session", 405},
		{"foreign match", "POST", "/grafana/api/ds/query?campaign_id=campaign-1&match_id=foreign", "https://example.test", "same-origin", "application/json", "admin-session", 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(c.method, c.path, strings.NewReader(`{}`))
			r.AddCookie(&http.Cookie{Name: grafanaMatchCookie, Value: "campaign-1.match-1"})
			r.Header.Set("Origin", c.origin)
			r.Header.Set("Sec-Fetch-Site", c.site)
			r.Header.Set("Content-Type", c.content)
			r.Header.Set("X-WEBAUTH-USER", "forged")
			r.Header.Set("X-Grafana-Org-Id", "999")
			r.Header.Set("X-Scope-OrgID", "foreign-match")
			if c.cookie != "" {
				r.AddCookie(&http.Cookie{Name: authentication.UserCookie, Value: c.cookie})
			}
			w := httptest.NewRecorder()
			h.handleGrafana(w, r)
			require.Equal(t, c.want, w.Code, w.Body.String())
		})
	}
	require.Equal(t, 3, calls)
}

// Only this fixture grants platform administrator; participant fixtures stay unchanged.
type grafanaAdminSessions struct{ fakeSessions }

func (s grafanaAdminSessions) AuthenticateSession(ctx context.Context, kind, hash string) (identity.Principal, error) {
	sum := sha256.Sum256([]byte("admin-session"))
	if hash == hex.EncodeToString(sum[:]) {
		return identity.Principal{Kind: identity.User, SubjectID: "admin-user", Role: "admin"}, nil
	}
	return s.fakeSessions.AuthenticateSession(ctx, kind, hash)
}

func TestGrafanaPublicSchemeUsesConfiguredOrigin(t *testing.T) {
	for _, secure := range []bool{true, false} {
		t.Run(map[bool]string{true: "https", false: "loopback-http"}[secure], func(t *testing.T) {
			origin, expectedScheme, incomingScheme := "https://field.example", "https", "http"
			if !secure {
				origin, expectedScheme, incomingScheme = "http://127.0.0.1:39888", "http", "https"
			}
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, expectedScheme, r.Header.Get("X-Forwarded-Proto"))
				w.WriteHeader(http.StatusNoContent)
			}))
			defer upstream.Close()
			target, _ := url.Parse(upstream.URL)
			reader := &retirementReader{}
			h := &handler{auth: authentication.Authenticator{Sessions: grafanaAdminSessions{}, Origin: origin}, reader: reader, matches: reader, grafanaAdmin: &retirementProvisioner{}, grafanaProxy: httputil.NewSingleHostReverseProxy(target)}
			request := httptest.NewRequest("GET", "/grafana/explore?campaign_id=campaign-1&match_id=match-1", nil)
			request.AddCookie(&http.Cookie{Name: authentication.UserCookie, Value: "admin-session"})
			request.Header.Set("X-Forwarded-Proto", incomingScheme)
			recorder := httptest.NewRecorder()
			h.handleGrafana(recorder, request)
			require.Equal(t, http.StatusNoContent, recorder.Code)
			cookies := recorder.Result().Cookies()
			require.Len(t, cookies, 1)
			require.Equal(t, grafanaMatchCookie, cookies[0].Name)
			require.Equal(t, secure, cookies[0].Secure)
		})
	}
}
