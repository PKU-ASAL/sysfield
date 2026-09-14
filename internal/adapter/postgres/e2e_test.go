package postgres_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/httpapi"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/adapter/sysbox"
	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/stretchr/testify/require"
)

// This file is the end-to-end test: it wires the concrete adapters together
// the way cmd/cyberfieldd does — the postgres store/reader, the sysbox client,
// the reconcile loop and the HTTP API — then seeds one assignment, converges a
// round, and reads the result back through the consumer contract. It lives in
// this package (not a separate tests/ package) so it shares testPool's
// CYBERFIELD_TEST_DATABASE_URL gate and seedFixture's frozen-roster setup, and
// so only one test binary ever calls postgres.Migrate against the shared CI
// database.

// fakeSysboxServer serves a topology that is already ready for any name. A
// single reconcile round therefore sees "ready" and commits the terminal
// outcome without ever issuing an apply.
func fakeSysboxServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/topologies", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"topologies":[]}`))
	})
	mux.HandleFunc("/v1/topologies/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/v1/topologies/")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"name": "` + name + `",
			"has_hcl": true,
			"status": {
				"observed_revision": "rev",
				"phase": "ready",
				"conditions": [
					{"type":"Applied","status":"True"},
					{"type":"Provisioned","status":"True"},
					{"type":"Asserted","status":"True"},
					{"type":"Ready","status":"True"}
				]
			}
		}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestEndToEndConvergeAndVerifyFlag(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()

	masterKey := []byte("e2e-master-key")
	// The value is randomized so each run produces a fresh digest: the shared
	// test database is never truncated, and a fixed value would collide with a
	// previous run's canary row, making verify-flag resolve to the wrong
	// assignment.
	value := canary.Value(randomID(t, "flag"))
	digest := canary.ComputeDigest(masterKey, value)

	// Seed the frozen roster and one assignment via SQL — there is no "build
	// campaign" use case yet, so seeding is the correct way to set the stage —
	// then add its canary digest.
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, err := pool.Exec(ctx, `INSERT INTO canaries (assignment_id, key, digest) VALUES ($1, 'flag', $2)`, f.AssignmentID, string(digest))
	require.NoError(t, err)

	// Wire the concrete adapters exactly as cmd/cyberfieldd does.
	sysboxClient, err := sysbox.NewClient(fakeSysboxServer(t).URL, 12*time.Second)
	require.NoError(t, err)

	store := postgres.NewAssignmentRepository(pool, 2)
	reader := newReadFixture(pool)
	scenarioStore := postgres.NewScenarioStore(pool)
	loop := reconcile.NewLoop(store, sysboxClient, sysboxClient, store, reconcile.ClockFunc(time.Now), masterKey)
	publisher := publish.New(scenarioStore, sysboxClient, publish.ClockFunc(time.Now))
	api := httpapi.New(httpapi.Dependencies{Campaigns: reader, Assignments: reader, Participants: reader, Codes: reader, Observer: sysboxClient, Scenarios: scenarioStore, Publisher: publisher, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: postgres.NewTeamTokenStore(pool), MasterKey: masterKey})

	// One round: the fake sysbox reports ready, so the loop commits the
	// terminal ready outcome for this assignment.
	report, err := loop.RunRound(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, report.Considered, 1, "the seeded assignment must be considered")

	// GET /v1/assignments/{id} projects phase=ready (from the observer) and
	// surfaces the committed outcome.
	detailRec := httptest.NewRecorder()
	detailReq := httptest.NewRequest(http.MethodGet, "/v1/assignments/"+f.AssignmentID, nil)
	api.ServeHTTP(detailRec, detailReq)
	require.Equal(t, http.StatusOK, detailRec.Code)

	var detail struct {
		AssignmentID string `json:"assignment_id"`
		TeamID       string `json:"team_id"`
		Phase        string `json:"phase"`
		Outcome      string `json:"outcome"`
	}
	require.NoError(t, json.Unmarshal(detailRec.Body.Bytes(), &detail))
	require.Equal(t, f.AssignmentID, detail.AssignmentID)
	require.Equal(t, "ready", detail.Phase)
	require.Equal(t, "ready", detail.Outcome)

	// The single most important assertion: a submitted flag resolves to its
	// owning team, not merely to "valid".
	verifyBody, err := json.Marshal(map[string]string{"value": string(value)})
	require.NoError(t, err)
	verifyRec := httptest.NewRecorder()
	verifyReq := httptest.NewRequest(http.MethodPost, "/v1/verify-flag", strings.NewReader(string(verifyBody)))
	verifyReq.Header.Set("Content-Type", "application/json")
	api.ServeHTTP(verifyRec, verifyReq)
	require.Equal(t, http.StatusOK, verifyRec.Code)

	var result struct {
		Valid              bool   `json:"valid"`
		TeamID             string `json:"team_id"`
		AssignmentID       string `json:"assignment_id"`
		ScenarioRevisionID string `json:"scenario_revision_id"`
	}
	require.NoError(t, json.Unmarshal(verifyRec.Body.Bytes(), &result))
	require.True(t, result.Valid)
	require.Equal(t, f.TeamID, result.TeamID, "a submitted flag must resolve to its owning team")
	require.Equal(t, f.AssignmentID, result.AssignmentID)
	require.Equal(t, f.RevisionID, result.ScenarioRevisionID)

	// A wrong value resolves to nothing and still returns 200.
	wrongRec := httptest.NewRecorder()
	wrongReq := httptest.NewRequest(http.MethodPost, "/v1/verify-flag", strings.NewReader(`{"value":"not-the-flag"}`))
	wrongReq.Header.Set("Content-Type", "application/json")
	api.ServeHTTP(wrongRec, wrongReq)
	require.Equal(t, http.StatusOK, wrongRec.Code)
	var wrong struct {
		Valid bool `json:"valid"`
	}
	require.NoError(t, json.Unmarshal(wrongRec.Body.Bytes(), &wrong))
	require.False(t, wrong.Valid)
}
