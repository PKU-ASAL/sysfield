package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type teamJoinEnrollmentStub struct{ redeemErr error }

type firstJoinEnrollmentStub struct {
	teamJoinEnrollmentStub
	revoked *bool
}

func (firstJoinEnrollmentStub) RedeemTeamToken(context.Context, string, string) (enrollment.Enrollment, error) {
	return enrollment.Enrollment{CampaignID: "c", TeamID: "red", ExpiresAt: time.Now().Add(time.Hour)}, nil
}

func (s firstJoinEnrollmentStub) RevokeSession(context.Context, string) error {
	if s.revoked != nil {
		*s.revoked = true
	}
	return nil
}

type joinAssignmentStub struct {
	assignmentStub
	rows []assignmentquery.Assignment
}

type activationSequenceStub struct{ ids []string }

func (s *activationSequenceStub) Activate(_ context.Context, _ identity.Principal, id string) error {
	s.ids = append(s.ids, id)
	return nil
}

func TestFirstLoginFillsConfiguredParallelSlots(t *testing.T) {
	activate := &activationSequenceStub{}
	s := &Server{
		oauth: &oauthRuntime{origin: "https://example.test"}, enrollment: firstJoinEnrollmentStub{},
		assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{
			{Assignment: campaign.Assignment{ID: "a-first", RedTeamID: "red"}, Ordinal: 0},
			{Assignment: campaign.Assignment{ID: "a-second", RedTeamID: "red"}, Ordinal: 1},
		}},
		matches:   matchReaderStub{groups: []matches.Match{{RedTeamID: "red", MaxActiveEnvironments: 2}}},
		activator: activate,
	}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 200 || len(activate.ids) != 0 {
		t.Fatalf("login status=%d activated=%v", w.Code, activate.ids)
	}
	if w.Header().Get("X-Sysfield-Audit-Team") != "red" || w.Header().Get("X-Sysfield-Audit-Campaign") != "c" || w.Header().Get("X-Sysfield-Audit-Kind") != "team" {
		t.Fatal("missing verified login identity")
	}
}

func (s joinAssignmentStub) ListAssignmentsForTeam(context.Context, string, string) ([]assignmentquery.Assignment, error) {
	rows := append([]assignmentquery.Assignment{}, s.rows...)
	for i := range rows {
		if rows[i].Release.Mode == "" {
			rows[i].Release = release.Evaluate(release.Auto, !rows[i].Assignment.Retired, nil)
		}
	}
	return rows, nil
}

func TestFirstRedTeamLoginActivatesFirstScenario(t *testing.T) {
	activate := &activationStub{}
	s := &Server{
		oauth:      &oauthRuntime{origin: "https://example.test"},
		enrollment: firstJoinEnrollmentStub{},
		assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{
			{Assignment: campaign.Assignment{ID: "a-first", RedTeamID: "red", Active: false}, Ordinal: 0},
			{Assignment: campaign.Assignment{ID: "a-second", RedTeamID: "red", Active: false}, Ordinal: 1},
		}},
		activator: activate,
	}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 200 || activate.id != "" {
		t.Fatalf("login status=%d activated=%q", w.Code, activate.id)
	}
}

func TestRepeatLoginDoesNotSwitchAwayFromCurrentScenario(t *testing.T) {
	activate := &activationStub{}
	s := &Server{
		oauth: &oauthRuntime{origin: "https://example.test"}, enrollment: firstJoinEnrollmentStub{},
		assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{
			{Assignment: campaign.Assignment{ID: "a-first", RedTeamID: "red", Active: false}, Ordinal: 0},
			{Assignment: campaign.Assignment{ID: "a-second", RedTeamID: "red", Active: true}, Ordinal: 1},
		}}, activator: activate,
	}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 200 || activate.id != "" {
		t.Fatalf("repeat login status=%d switched=%q", w.Code, activate.id)
	}
}

func TestEnvironmentFailureDoesNotInvalidateLogin(t *testing.T) {
	revoked := false
	s := &Server{
		oauth: &oauthRuntime{origin: "https://example.test"}, enrollment: firstJoinEnrollmentStub{revoked: &revoked},
		assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{{Assignment: campaign.Assignment{ID: "a-first", RedTeamID: "red"}}}},
		activator:   &activationStub{err: errors.New("database unavailable")},
	}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 200 || revoked {
		t.Fatalf("failed login status=%d session revoked=%t", w.Code, revoked)
	}
}

func (s teamJoinEnrollmentStub) IssueTeamToken(context.Context, string, string, string, time.Time) (enrollment.Enrollment, error) {
	return enrollment.Enrollment{}, nil
}
func (s teamJoinEnrollmentStub) IssueTeamTokenIfMissing(context.Context, string, string, string, time.Time) (enrollment.Enrollment, bool, error) {
	return enrollment.Enrollment{}, false, nil
}
func (s teamJoinEnrollmentStub) RevokeTeamToken(context.Context, string, string) error { return nil }
func (s teamJoinEnrollmentStub) RedeemTeamToken(context.Context, string, string) (enrollment.Enrollment, error) {
	return enrollment.Enrollment{}, s.redeemErr
}
func (s teamJoinEnrollmentStub) Session(context.Context, string) (enrollment.Session, error) {
	return enrollment.Session{}, nil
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
	if w.Header().Get("X-Sysfield-Audit-Team") != "" || w.Header().Get("X-Sysfield-Audit-Campaign") != "" {
		t.Fatal("rejected login returned an audit identity")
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
		enrollment: teamJoinEnrollmentStub{redeemErr: enrollment.ErrCampaignNotOpen},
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

func TestLoginDoesNotActivateExplicitlyImportedEnvironments(t *testing.T) {
	activate := &activationSequenceStub{}
	s := &Server{assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{
		{Assignment: campaign.Assignment{ID: "imported", RedTeamID: "red", RuntimeIdentity: "rev:imported"}},
		{Assignment: campaign.Assignment{ID: "retired", RedTeamID: "red", Retired: true}},
	}}, activator: activate}
	if err := s.activateInitialEnvironments(t.Context(), "c", "red", identity.Principal{}); err != nil {
		t.Fatal(err)
	}
	if len(activate.ids) != 0 {
		t.Fatalf("login activated imported environments: %v", activate.ids)
	}
}
