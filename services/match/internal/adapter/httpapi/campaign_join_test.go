package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type joinSessions struct {
	localTestStore
	allowed bool
}

func (s *joinSessions) AllowJoinAttempt(context.Context, string) (bool, error)         { return s.allowed, nil }
func (s *joinSessions) SelectMembership(context.Context, string, string, string) error { return nil }
func (s *joinSessions) FindAccessCampaign(context.Context, string) (string, error) {
	return "campaign", nil
}

type joinBuilder struct {
	builder
	input buildcampaign.AddTeamInput
	calls int
}

func (b *joinBuilder) AddTeam(_ context.Context, _ []byte, in buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error) {
	b.input = in
	b.calls++
	return buildcampaign.AddTeamResult{TeamID: "internal-team"}, nil
}
func TestJoinRoutesUseSameCodeAndLimiter(t *testing.T) {
	for _, compat := range []bool{false, true} {
		for _, tc := range []struct {
			body, status string
			allowed      bool
			want         int
		}{
			{`{"access_code":"  TEST-CODE  ","campaign_id":"campaign"}`, "approved", true, 200},
			{`{"access_code":"test-code"}`, "approved", false, 429},
			{`{"access_code":"test-code"}`, "suspended", true, 403},
			{`{"access_code":42}`, "approved", true, 400},
		} {
			sessions := &joinSessions{allowed: tc.allowed}
			sessions.saved = browserauth.Session{TokenHash: opaqueHash("session"), Mode: "oidc", User: browserauth.User{ID: "user", Name: "Test", Status: tc.status}}
			b := &joinBuilder{}
			s := &Server{sessions: sessions, builder: b, authMode: "oidc", masterKey: []byte(strings.Repeat("k", 32)), oauth: &oauthRuntime{store: sessions}}
			// Set a trusted browser origin through the same runtime used in production.
			s.oauth.origin = "https://example.test"
			path := "/v1/campaigns/campaign/join"
			if compat {
				path = "/auth/oauth/join"
			}
			r := httptest.NewRequest("POST", path, strings.NewReader(tc.body))
			r.SetPathValue("campaign_id", "campaign")
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
			r.Header.Set("Origin", s.authOrigin())
			r.Header.Set("X-CSRF-Token", s.csrfToken(sessions.saved.TokenHash))
			w := httptest.NewRecorder()
			if compat {
				s.handleOAuthJoin(w, r)
			} else {
				s.handleCampaignJoin(w, r)
			}
			if w.Code != tc.want {
				t.Fatalf("compat=%v got=%d want=%d %s", compat, w.Code, tc.want, w.Body.String())
			}
			if tc.want == 200 {
				if b.calls != 1 || b.input.MemberUserID != "user" || b.input.TeamID != "" || b.input.AccessCodeHash != accessCodeHash("test-code") {
					t.Fatal("join did not preserve trusted admission input")
				}
			} else if b.calls != 0 {
				t.Fatal("rejected request reached enrollment")
			}
		}
	}
}
