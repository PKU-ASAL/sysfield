package httpapi

import (
	"context"
	"encoding/json"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type teamJoinEnrollmentStub struct{ redeemErr error }

func (s teamJoinEnrollmentStub) IssueTeamToken(context.Context, string, string, string, time.Time) (postgres.TeamEnrollment, error) {
	return postgres.TeamEnrollment{}, nil
}
func (s teamJoinEnrollmentStub) RevokeTeamToken(context.Context, string, string) error { return nil }
func (s teamJoinEnrollmentStub) RedeemTeamToken(context.Context, string, string) (postgres.TeamEnrollment, error) {
	return postgres.TeamEnrollment{}, s.redeemErr
}
func (s teamJoinEnrollmentStub) Session(context.Context, string) (postgres.TeamSession, error) {
	return postgres.TeamSession{}, nil
}
func (s teamJoinEnrollmentStub) RevokeSession(context.Context, string) error { return nil }
func (s teamJoinEnrollmentStub) RevokeTeamSessions(context.Context, string, string) error {
	return nil
}

func TestTeamJoinRejectsCrossSite(t *testing.T) {
	s := &Server{oauth: &oauthRuntime{origin: "https://example.test"}}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"abcdefghijklmnopqrst"}`))
	r.Header.Set("Origin", "https://evil.test")
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 403 {
		t.Fatalf("got %d want 403", w.Code)
	}
}

func TestTeamTokenRequiresReusableStore(t *testing.T) {
	s := &Server{oauth: &oauthRuntime{origin: "https://example.test"}, enrollment: nil}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 503 {
		t.Fatalf("got %d", w.Code)
	}
}

func TestTeamJoinReportsCampaignNotOpen(t *testing.T) {
	s := &Server{
		oauth:      &oauthRuntime{origin: "https://example.test"},
		enrollment: teamJoinEnrollmentStub{redeemErr: postgres.ErrCampaignNotOpen},
	}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 409 {
		t.Fatalf("got %d want 409", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] != "比赛尚未开赛，请等待管理员开赛" {
		t.Fatalf("unexpected error %q", body["error"])
	}
}
