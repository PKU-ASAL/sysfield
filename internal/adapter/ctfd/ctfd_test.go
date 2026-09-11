package ctfd_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/stretchr/testify/require"
)

func TestChallengeIDFindsMatchingRevision(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Token secret", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/api/v1/challenges":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"name":"a/flag"},{"id":2,"name":"b/flag"}]}`))
		case "/api/v1/challenges/1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":1,"connection_info":"{\"campaign_id\":\"l1\",\"scenario_revision_id\":\"rev-a\"}"}}`))
		case "/api/v1/challenges/2":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":2,"connection_info":"{\"campaign_id\":\"l1\",\"scenario_revision_id\":\"rev-b\"}"}}`))
		}
	}))
	defer srv.Close()

	client := ctfd.NewClient(srv.URL, "secret")
	id, err := client.ChallengeID(context.Background(), "l1", "rev-b")
	require.NoError(t, err)
	require.Equal(t, 2, id)
}

func TestChallengeIDDisambiguatesCampaign(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/challenges":
			_, _ = w.Write([]byte(`{"success":true,"data":[{"id":1,"name":"a/flag"},{"id":2,"name":"b/flag"}]}`))
		case "/api/v1/challenges/1":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":1,"connection_info":"{\"campaign_id\":\"l1\",\"scenario_revision_id\":\"rev-x\"}"}}`))
		case "/api/v1/challenges/2":
			_, _ = w.Write([]byte(`{"success":true,"data":{"id":2,"connection_info":"{\"campaign_id\":\"demo\",\"scenario_revision_id\":\"rev-x\"}"}}`))
		}
	}))
	defer srv.Close()

	client := ctfd.NewClient(srv.URL, "secret")
	// Same revision shared by two campaigns: demo's challenge is #2, not #1.
	id, err := client.ChallengeID(context.Background(), "demo", "rev-x")
	require.NoError(t, err)
	require.Equal(t, 2, id)
}

func TestAccessParsesBundle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/cyberfield/access", r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		_, _ = w.Write([]byte(`{"assignment_id":"asg-1","wireguard_config":"[Interface]","team_token":"ctfd_tok","task":"题面","challenges":[{"flag_name":"flag","challenge_id":7}]}`))
	}))
	defer srv.Close()

	client := ctfd.NewClient(srv.URL, "secret")
	bundle, err := client.Access(context.Background(), 7, "l1-team-a", "team-a")
	require.NoError(t, err)
	require.Equal(t, "asg-1", bundle.AssignmentID)
	require.Equal(t, "ctfd_tok", bundle.TeamToken)
	require.Equal(t, "题面", bundle.Task)
	require.Len(t, bundle.Challenges, 1)
	require.Equal(t, "flag", bundle.Challenges[0].FlagName)
	require.Equal(t, 7, bundle.Challenges[0].ChallengeID)
}

func TestAccessSurfacesPluginError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid credentials"}`))
	}))
	defer srv.Close()

	client := ctfd.NewClient(srv.URL, "secret")
	_, err := client.Access(context.Background(), 1, "x", "y")
	require.Error(t, err)
	require.Contains(t, err.Error(), "invalid credentials")
}
