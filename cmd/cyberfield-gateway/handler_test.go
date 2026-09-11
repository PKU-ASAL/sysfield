package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

var testKey = []byte("0123456789abcdef0123456789abcdef") // 32 bytes

type fakeReader struct {
	assignment postgres.AssignmentRow
	err        error
}

func (f fakeReader) GetAssignment(context.Context, string) (postgres.AssignmentRow, error) {
	return f.assignment, f.err
}

func newTestHandler(t *testing.T, reader assignmentReader, upstreamURL string) http.Handler {
	t.Helper()
	h, err := newHandler(testKey, reader, upstreamURL)
	require.NoError(t, err)
	return h
}

func doRequest(h http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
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

	reader := fakeReader{assignment: postgres.AssignmentRow{
		Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a"},
	}}
	h := newTestHandler(t, reader, upstream.URL)
	token := access.SignContestantToken(testKey, "campaign-1", "team-a")

	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"observations"`)
}

func TestObservationsRejectsBadToken(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	h := newTestHandler(t, fakeReader{}, upstream.URL)
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", "not-a-token")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestObservationsRejectsOtherTeam(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	// The assignment belongs to team-a; the token is team-b's.
	reader := fakeReader{assignment: postgres.AssignmentRow{
		Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a"},
	}}
	h := newTestHandler(t, reader, upstream.URL)
	token := access.SignContestantToken(testKey, "campaign-1", "team-b")

	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestObservationsRejectsNonGet(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Fatal("upstream must not be reached")
	}))
	defer upstream.Close()

	h := newTestHandler(t, fakeReader{}, upstream.URL)
	token := access.SignContestantToken(testKey, "campaign-1", "team-a")

	rec := doRequest(h, http.MethodPost, "/v1/assignments/asg-1/observations", token)
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}
