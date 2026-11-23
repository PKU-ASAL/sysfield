package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

var testKey = []byte("0123456789abcdef0123456789abcdef") // 32 bytes

type fakeReader struct {
	assignment assignmentquery.Assignment
	err        error
}

type assignmentOnlyReader struct{}

func (assignmentOnlyReader) GetAssignment(context.Context, string) (assignmentquery.Assignment, error) {
	return assignmentquery.Assignment{}, nil
}

func TestGatewayRequiresMatchMembershipReader(t *testing.T) {
	_, err := newHandler(authentication.Authenticator{}, assignmentOnlyReader{}, "http://unused", "", testCursorKey)
	require.ErrorContains(t, err, "Match membership reader")
}

type matchReader struct {
	fakeReader
	groups []matches.Match
}

type mutableMatchReader struct {
	fakeReader
	group matches.Match
}

func (m *mutableMatchReader) ListMatches(context.Context, string) ([]matches.Match, error) {
	return []matches.Match{m.group}, nil
}

func (m matchReader) ListMatches(context.Context, string) ([]matches.Match, error) {
	return m.groups, nil
}

func (f fakeReader) GetAssignment(_ context.Context, id string) (assignmentquery.Assignment, error) {
	row := f.assignment
	if row.Release.Mode == "" {
		row.Release = release.Evaluate(release.Auto, !row.Assignment.Retired, nil)
	}
	if row.Assignment.ID == "" {
		row.Assignment.ID = id
	}
	return row, f.err
}

func (f fakeReader) ListMatches(context.Context, string) ([]matches.Match, error) {
	a := f.assignment.Assignment
	if a.ID == "" {
		a.ID = "asg-1"
	}
	return []matches.Match{{
		ID: campaign.DeriveOffensiveMatchID(a.CampaignID, a.RedTeamID), RedTeamID: a.RedTeamID,
		BlueTeamID: a.BlueTeamID, Environments: []matches.Environment{{AssignmentID: a.ID}},
	}}, nil
}

func newTestHandler(t *testing.T, reader assignmentReader, upstreamURL, lokiURL string) http.Handler {
	t.Helper()
	h, err := newHandler(authentication.Authenticator{Sessions: fakeSessions{}}, reader, upstreamURL, lokiURL, testCursorKey)
	require.NoError(t, err)
	return h
}

func doRequest(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "sysfield_session", Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestObservationsAuthorizedProxies(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/assignments/asg-1/observations", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"observations":[]}`))
	}))
	defer upstream.Close()

	reader := fakeReader{assignment: assignmentquery.Assignment{
		Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team"},
	}}
	h := newTestHandler(t, reader, upstream.URL, "")
	token := "campaign-1/team-a"

	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"observations"`)
}

func TestObservationsRejectsBadToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	h := newTestHandler(t, fakeReader{}, upstream.URL, "")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", "not-a-token")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestObservationsRejectsOtherTeam(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	// The assignment belongs to team-a; the token is team-b's.
	reader := fakeReader{assignment: assignmentquery.Assignment{
		Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team"},
	}}
	h := newTestHandler(t, reader, upstream.URL, "")
	token := "campaign-1/team-b"

	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestObservationsRejectsNonGet(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	h := newTestHandler(t, fakeReader{}, upstream.URL, "")
	token := "campaign-1/team-a"

	rec := doRequest(h, http.MethodPost, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestObservationsStreamInjectsTopology(t *testing.T) {
	var gotQuery string
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/loki/api/v1/query_range", r.URL.Path)
		gotQuery = r.URL.Query().Get("query")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[]}}`))
	}))
	defer loki.Close()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("sysfield-match upstream must not be reached for stream")
	}))
	defer upstream.Close()

	reader := fakeReader{assignment: assignmentquery.Assignment{
		Assignment: campaign.Assignment{
			CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team",
			ScenarioRevisionID: "rev-9", Generation: 0,
		},
	}}
	h := newTestHandler(t, reader, upstream.URL, loki.URL)
	token := "campaign-1/team-a"

	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?event_type=process_kprobe&limit=5", token)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"status":"success"`)

	// The topology label is derived server-side and injected into the LogQL —
	// the caller cannot name another team's topology.
	topology, err := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf(`{topology="%s", event_type="process_kprobe"}`, topology), gotQuery)
}

type fakeSessions struct{}

func (fakeSessions) Session(_ context.Context, hash string) (browserauth.Session, error) {
	for _, team := range []string{"team-a", "team-b"} {
		sum := sha256.Sum256([]byte("campaign-1/" + team))
		if hex.EncodeToString(sum[:]) == hash {
			return browserauth.Session{User: browserauth.User{ID: "user-" + team}, CampaignID: "campaign-1", TeamID: team}, nil
		}
	}
	return browserauth.Session{}, errors.New("expired")
}
func (fakeSessions) Memberships(_ context.Context, userID string) ([]browserauth.Membership, error) {
	return []browserauth.Membership{{CampaignID: "campaign-1", TeamID: strings.TrimPrefix(userID, "user-")}}, nil
}

func TestObservationsStreamRejectsLogQLInjection(t *testing.T) {
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://upstream.invalid", "http://loki.invalid")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?event_type=x%22%7D%20or%20%7Btopology%3D%22other", "campaign-1/team-a")
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func (f fakeSessions) AuthenticateSession(ctx context.Context, kind, hash string) (identity.Principal, error) {
	a, err := f.Session(ctx, hash)
	if err != nil {
		return identity.Principal{}, identity.ErrUnauthenticated
	}
	return identity.Principal{Kind: identity.User, SubjectID: a.User.ID, CampaignID: a.CampaignID, TeamID: a.TeamID}, nil
}

func TestRedTeamCannotReadTargetTelemetry(t *testing.T) {
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", RedTeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://upstream.invalid", "http://loki.invalid")
	for _, suffix := range []string{"", "/stream", "/export"} {
		w := doRequest(h, http.MethodGet, "/v1/assignments/a/observations"+suffix, "campaign-1/team-a")
		if w.Code != 403 {
			t.Fatalf("%s returned %d instead of denying red telemetry", suffix, w.Code)
		}
	}
}

func TestObservationAuthorizationUsesCurrentMatchBlueBinding(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"observations":[]}`))
	}))
	defer upstream.Close()
	assignment := assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "campaign-1", TeamID: "red-team", RedTeamID: "red-team", BlueTeamID: "stale-blue",
	}}
	groupID := campaign.DeriveOffensiveMatchID("campaign-1", "red-team")
	reader := matchReader{fakeReader: fakeReader{assignment: assignment}, groups: []matches.Match{{
		ID: groupID, CampaignID: "campaign-1", RedTeamID: "red-team", BlueTeamID: "team-b",
		Environments: []matches.Environment{{AssignmentID: "asg-1"}},
	}}}
	h := newTestHandler(t, reader, upstream.URL, "")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", "campaign-1/team-b")
	require.Equal(t, http.StatusOK, rec.Code)
	rec = doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", "campaign-1/team-a")
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestObservationStreamUsesAdversarialPairTenant(t *testing.T) {
	groupID := campaign.DeriveAdversarialMatchID("campaign-1", "red-team", "team-a")
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, groupID, r.Header.Get("X-Scope-OrgID"))
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[]}}`))
	}))
	defer loki.Close()
	reader := matchReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "campaign-1", TeamID: "red-team", RedTeamID: "red-team", BlueTeamID: "team-a", ScenarioRevisionID: "rev-9",
	}}}, groups: []matches.Match{{ID: groupID, CampaignID: "campaign-1", RedTeamID: "red-team", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "asg-1"}}}}}
	h := newTestHandler(t, reader, "http://unused", loki.URL)
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream", "campaign-1/team-a")
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestAdversarialBlueCannotReadAnotherPairingForSameRed(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"observations":[]}`))
	}))
	defer upstream.Close()
	reader := matchReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-c", CampaignID: "campaign-1", TeamID: "red-team", RedTeamID: "red-team", BlueTeamID: "team-a",
	}}}, groups: []matches.Match{
		{ID: campaign.DeriveAdversarialMatchID("campaign-1", "red-team", "team-b"), RedTeamID: "red-team", BlueTeamID: "team-b", Environments: []matches.Environment{{AssignmentID: "asg-b"}}},
		{ID: campaign.DeriveAdversarialMatchID("campaign-1", "red-team", "team-a"), RedTeamID: "red-team", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "asg-c"}}},
	}}
	h := newTestHandler(t, reader, upstream.URL, "")
	require.Equal(t, http.StatusForbidden, doRequest(h, http.MethodGet, "/v1/assignments/asg-c/observations", "campaign-1/team-b").Code)
	require.Equal(t, http.StatusOK, doRequest(h, http.MethodGet, "/v1/assignments/asg-c/observations", "campaign-1/team-a").Code)
}

func TestObservationRejectsUnlinkedAssignmentEvenWithLegacyBlueSeat(t *testing.T) {
	reader := matchReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "campaign-1", RedTeamID: "red-team", BlueTeamID: "team-a",
	}}}}
	h := newTestHandler(t, reader, "http://unused", "")
	require.Equal(t, http.StatusForbidden, doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", "campaign-1/team-a").Code)
}

func TestObservationCursorCannotCrossMatchTenantChange(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "red-team", "rev-9", 0)
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// One record after the first page keeps the traversal open, so the
		// first response carries a continuation cursor bound to the tenant.
		values := "[]"
		if start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64); start > 1 {
			values = `[["90000000000","later"]]`
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"streams","result":[{"stream":{"topology":"` + topology + `"},"values":` + values + `}]}}`))
	}))
	defer loki.Close()
	reader := &mutableMatchReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "campaign-1", TeamID: "red-team", RedTeamID: "red-team", BlueTeamID: "team-a", ScenarioRevisionID: "rev-9",
	}}}, group: matches.Match{ID: "match-group-first", RedTeamID: "red-team", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "asg-1"}}}}
	h := newTestHandler(t, reader, "http://unused", loki.URL)
	first := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?start=1&end=120000000001", "campaign-1/team-a")
	require.Equal(t, http.StatusOK, first.Code)
	var body struct {
		Pagination struct {
			NextCursor string `json:"next_cursor"`
		} `json:"pagination"`
	}
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &body))
	require.NotEmpty(t, body.Pagination.NextCursor)
	reader.group.ID = "match-group-second"
	second := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?cursor="+body.Pagination.NextCursor, "campaign-1/team-a")
	require.Equal(t, http.StatusBadRequest, second.Code)
}

func TestRetiredObservationsAreUnavailableToCompetitors(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"observations":[]}`)) }))
	defer upstream.Close()
	reader := &mutableMatchReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", TeamID: "red", RedTeamID: "red", BlueTeamID: "team-a", Retired: true, HistoryVisible: true}}}, group: matches.Match{ID: "m", CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "asg-1", Retired: true}}}}
	h := newTestHandler(t, reader, upstream.URL, "")
	for _, suffix := range []string{"", "/stream", "/export?cursor=old"} {
		require.Equal(t, 403, doRequest(h, "GET", "/v1/assignments/asg-1/observations"+suffix, "campaign-1/team-a").Code)
	}
}
