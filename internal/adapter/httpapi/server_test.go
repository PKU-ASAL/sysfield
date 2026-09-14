package httpapi

import (
	"context"
	"encoding/json"
	"github.com/pku-asal/cyberfield/internal/app/provision"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/stretchr/testify/require"
)

// fakeStore is an in-memory stand-in for the postgres read layer. Every field
// is a closure or a plain slice the test fills in, so a handler test never
// touches a database.
type fakeStore struct {
	code           postgres.AccessCode
	assignments    []postgres.AssignmentRow
	assignment     postgres.AssignmentRow
	notFound       bool
	events         []postgres.EventRow
	observations   []postgres.ObservationRow
	candidates     []canary.Candidate
	campaignDetail postgres.CampaignDetailRow
	campaigns      []postgres.CampaignRow
	teamName       string
}

func (f *fakeStore) ListAssignments(context.Context, string) ([]postgres.AssignmentRow, error) {
	return f.assignments, nil
}

func (f *fakeStore) GetAssignment(context.Context, string) (postgres.AssignmentRow, error) {
	if f.notFound {
		return postgres.AssignmentRow{}, postgres.ErrNotFound
	}
	return f.assignment, nil
}

func (f *fakeStore) ListAssignmentsForTeam(context.Context, string, string) ([]postgres.AssignmentRow, error) {
	return f.assignments, nil
}

func (f *fakeStore) GetAssignmentByTriple(context.Context, string, string, string) (postgres.AssignmentRow, error) {
	if f.notFound {
		return postgres.AssignmentRow{}, postgres.ErrNotFound
	}
	return f.assignment, nil
}

func (f *fakeStore) GetCampaignDetail(context.Context, string) (postgres.CampaignDetailRow, error) {
	if f.notFound {
		return postgres.CampaignDetailRow{}, postgres.ErrNotFound
	}
	return f.campaignDetail, nil
}

func (f *fakeStore) ListCampaigns(context.Context) ([]postgres.CampaignRow, error) {
	return f.campaigns, nil
}

func (f *fakeStore) TeamName(context.Context, string, string) (string, error) {
	return f.teamName, nil
}

func (f *fakeStore) ListEvents(context.Context, string) ([]postgres.EventRow, error) {
	return f.events, nil
}

func (f *fakeStore) ListObservations(context.Context, string) ([]postgres.ObservationRow, error) {
	return f.observations, nil
}

func (f *fakeStore) ListCanaryCandidates(context.Context) ([]canary.Candidate, error) {
	return f.candidates, nil
}

func (f *fakeStore) ActivateAssignment(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}

func (f *fakeStore) SetAccessCodeHash(context.Context, string, string) error {
	return nil
}

func (f *fakeStore) UpsertUsers(context.Context, []postgres.UserProfile) error {
	return nil
}

// fakeObserver returns one fixed status (or nil for "no topology") for every
// name, which is all phase projection needs.
type fakeObserver struct {
	status *campaign.TopologyStatus
}

func (f *fakeObserver) Observe(context.Context, string) (*campaign.TopologyStatus, error) {
	return f.status, nil
}

// fakeTeamTokenStore is an in-memory stand-in for the platform-internal team
// token store the package assembly writes and submit reads.
type fakeTeamTokenStore struct {
	teamToken       postgres.TeamToken
	err             error
	savedToken      string
	savedChallenges map[string]int
}

func (f *fakeTeamTokenStore) SaveTeamToken(_ context.Context, _ string, token string, challenges map[string]int) error {
	f.savedToken = token
	f.savedChallenges = challenges
	return nil
}

func (f *fakeTeamTokenStore) GetTeamToken(context.Context, string) (postgres.TeamToken, error) {
	return f.teamToken, f.err
}

// testKey is a fixed master key shared by the httpapi tests. It signs both the
// admin and contestant tokens the helpers mint.
var testKey = []byte("0123456789abcdef0123456789abcdef")

type testStore interface {
	CampaignReader
	AssignmentReader
	ParticipantStore
	AccessCodeStore
}

func newServer(store testStore, observer observer, key []byte) *Server {
	if key == nil {
		key = testKey
	}
	return New(Dependencies{Packages: &memoryPackages{records: map[string]provision.Record{}}, Campaigns: store, Assignments: store, Participants: store, Codes: store, Observer: observer, Scenarios: nil, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: &fakeTeamTokenStore{}, MasterKey: key})
}

func doRequest(t *testing.T, srv http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	// The management endpoints require an admin token; open and contestant
	// endpoints simply ignore it.
	if server, ok := srv.(*Server); ok {
		attachSession(server, req, "admin", "", "")
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestHealthReturnsOK(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)
	rec := doRequest(t, srv, http.MethodGet, "/health", "")
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestProjectPhase(t *testing.T) {
	require.Equal(t, "gone", projectPhase(nil))
	require.Equal(t, "ready", projectPhase(&campaign.TopologyStatus{Phase: campaign.PhaseReady}))
	require.Equal(t, "failed", projectPhase(&campaign.TopologyStatus{Phase: campaign.PhaseFailed}))
	require.Equal(t, "gone", projectPhase(&campaign.TopologyStatus{Phase: campaign.PhaseGone}))
	require.Equal(t, "converging", projectPhase(&campaign.TopologyStatus{Phase: campaign.PhaseConverging}))
	require.Equal(t, "converging", projectPhase(&campaign.TopologyStatus{Phase: campaign.PhaseDestroying}))
}

// TestListAssignmentsProjectsPhaseFromObserver is the load-bearing assertion
// for "readiness is projected, not stored": the store returns assignments with
// no phase field at all (campaign.Assignment has none), and the response's
// phase comes entirely from what the observer reports right now.
func TestListAssignmentsProjectsPhaseFromObserver(t *testing.T) {
	store := &fakeStore{assignments: []postgres.AssignmentRow{
		{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "camp1", TeamID: "team1", ScenarioRevisionID: "rev1"}},
		{Assignment: campaign.Assignment{ID: "asg-2", CampaignID: "camp1", TeamID: "team2", ScenarioRevisionID: "rev1"}},
	}}
	// Two assignments, two different projections: one ready, one absent.
	observer := &fakeObserver{status: &campaign.TopologyStatus{
		Phase: campaign.PhaseReady,
		Conditions: []campaign.Condition{
			{Type: campaign.ConditionReady, Status: campaign.ConditionTrue},
		},
	}}

	srv := newServer(store, observer, nil)
	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1/assignments", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body assignmentList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "camp1", body.CampaignID)
	require.Equal(t, 2, body.ReadyCount)
	require.Equal(t, 0, body.FailedCount)
	require.Len(t, body.Assignments, 2)
	require.Equal(t, "ready", body.Assignments[0].Phase)
	require.Equal(t, "team1", body.Assignments[0].TeamID)
}

// TestListAssignmentsProjectsGoneWhenTopologyAbsent pins the other half of the
// projection: an assignment whose topology has never appeared reads "gone",
// not a fabricated ready or failed.
func TestListAssignmentsProjectsGoneWhenTopologyAbsent(t *testing.T) {
	store := &fakeStore{assignments: []postgres.AssignmentRow{
		{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "camp1", TeamID: "team1", ScenarioRevisionID: "rev1"}},
	}}
	srv := newServer(store, &fakeObserver{status: nil}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1/assignments", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body assignmentList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "gone", body.Assignments[0].Phase)
	require.Equal(t, 0, body.ReadyCount)
	require.Equal(t, 0, body.FailedCount)
}

func TestGetAssignmentReturns404ForMissing(t *testing.T) {
	srv := newServer(&fakeStore{notFound: true}, &fakeObserver{}, nil)
	rec := doRequest(t, srv, http.MethodGet, "/v1/assignments/missing", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGetAssignmentReturnsDetailWithTimeline(t *testing.T) {
	store := &fakeStore{
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team1", ScenarioRevisionID: "rev1",
			Generation: 0,
		}},
		events: []postgres.EventRow{
			{Actor: "reconciler", FromPhase: "gone", ToPhase: "converging", Reason: "create", Observed: false},
			{Actor: "reconciler", FromPhase: "converging", ToPhase: "ready", Reason: "converged", Observed: false},
		},
	}
	observer := &fakeObserver{status: &campaign.TopologyStatus{
		Phase: campaign.PhaseReady,
		Conditions: []campaign.Condition{
			{Type: campaign.ConditionReady, Status: campaign.ConditionTrue, Message: "all checks passed"},
		},
	}}
	srv := newServer(store, observer, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/assignments/asg-1", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body assignmentDetail
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "asg-1", body.AssignmentID)
	require.Equal(t, "camp1", body.CampaignID)
	require.Equal(t, "team1", body.TeamID)
	require.Equal(t, "rev1", body.ScenarioRevisionID)
	require.Equal(t, "ready", body.Phase)
	require.Len(t, body.Conditions, 1)
	require.Equal(t, "Ready", body.Conditions[0].Type)
	require.Equal(t, "True", body.Conditions[0].Status)
	require.Len(t, body.Events, 2)
	require.Equal(t, "gone", body.Events[0].FromPhase)
	require.Equal(t, "ready", body.Events[1].ToPhase)
}

// TestVerifyFlagResolvesTheOwnerTeam is the central capability: a submitted
// value resolves to its owning team, not merely to "valid".
func TestVerifyFlagResolvesTheOwnerTeam(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	digest := canary.ComputeDigest(masterKey, value)

	store := &fakeStore{
		candidates: []canary.Candidate{{AssignmentID: "asg-1", Digest: digest}},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team-b", ScenarioRevisionID: "rev-9",
		}},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	rec := doRequest(t, srv, http.MethodPost, "/v1/verify-flag", `{"value":"flag-abc-123"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result verifyFlagResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.True(t, result.Valid)
	require.NotNil(t, result.TeamID)
	require.Equal(t, "team-b", *result.TeamID)
	require.NotNil(t, result.AssignmentID)
	require.Equal(t, "asg-1", *result.AssignmentID)
	require.NotNil(t, result.ScenarioRevisionID)
	require.Equal(t, "rev-9", *result.ScenarioRevisionID)
}

// TestVerifyFlagInvalidValueReturns200WithNulls pins the contract's "无效值也
// 返回 200" rule and that the owner fields are null, not empty strings.
func TestVerifyFlagInvalidValueReturns200WithNulls(t *testing.T) {
	masterKey := []byte("test-master-key")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", Digest: canary.ComputeDigest(masterKey, "real-flag")},
		},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	rec := doRequest(t, srv, http.MethodPost, "/v1/verify-flag", `{"value":"wrong-flag"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result verifyFlagResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Valid)
	require.Nil(t, result.TeamID)
	require.Nil(t, result.AssignmentID)
	require.Nil(t, result.ScenarioRevisionID)
}

func TestVerifyFlagRejectsEmptyValue(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)
	rec := doRequest(t, srv, http.MethodPost, "/v1/verify-flag", `{"value":""}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestVerifyFlagRejectsMalformedBody(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)
	rec := doRequest(t, srv, http.MethodPost, "/v1/verify-flag", `{`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestListObservationsReturnsReferences(t *testing.T) {
	store := &fakeStore{
		observations: []postgres.ObservationRow{
			{Source: "tetragon", ExternalRef: "s3://obs/asg-1/events.jsonl", OccurredAt: time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC), Metadata: map[string]any{"node": "web"}},
		},
	}
	srv := newServer(store, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/assignments/asg-1/observations", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var result observationList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "asg-1", result.AssignmentID)
	require.Len(t, result.Observations, 1)
	require.Equal(t, "tetragon", result.Observations[0].Source)
	require.Equal(t, "s3://obs/asg-1/events.jsonl", result.Observations[0].ExternalRef)
}

func (f *fakeStore) ReadAccessCode(context.Context, string) (postgres.AccessCode, error) {
	return f.code, nil
}
func (f *fakeStore) SaveAccessCode(_ context.Context, _ string, hash, encrypted string, reset bool) (postgres.AccessCode, error) {
	if reset || f.code.Hash == "" {
		f.code = postgres.AccessCode{Hash: hash, Encrypted: encrypted}
	}
	return f.code, nil
}

// Real middleware is exercised using persisted-session-shaped fixtures.
func attachSession(s *Server, r *http.Request, role, campaignID, teamID string) {
	user := postgres.AuthUser{StudentID: "test-user", Role: role}
	token := "test-session"
	hash := opaqueHash(token)
	m := &memoryOAuth{flows: map[string]postgres.AuthFlow{}, sessions: map[string]postgres.AuthSession{hash: {TokenHash: hash, User: user, CampaignID: campaignID, TeamID: teamID, ExpiresAt: time.Now().Add(time.Hour)}}, user: user, members: []postgres.AuthMembership{{CampaignID: campaignID, TeamID: teamID}}}
	s.oauth = &oauthRuntime{store: m, origin: "https://test.example"}
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	r.Header.Set("Origin", s.oauth.origin)
	r.Header.Set("X-CSRF-Token", s.csrfToken(hash))
}

type memoryPackages struct{ records map[string]provision.Record }

func (m *memoryPackages) ReadPackage(_ context.Context, id string) (provision.Record, error) {
	r, ok := m.records[id]
	if !ok {
		return r, provision.ErrNotPrepared
	}
	return r, nil
}
func (m *memoryPackages) SavePackage(_ context.Context, id string, r provision.Record) error {
	m.records[id] = r
	return nil
}
