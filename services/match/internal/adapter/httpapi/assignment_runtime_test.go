package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	appreset "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type fakeResetStatus struct {
	requests []appreset.Request
	err      error
}

func (f fakeResetStatus) ListRequests(context.Context, identity.Principal, string) ([]appreset.Request, error) {
	return f.requests, f.err
}
func (f fakeResetStatus) AcknowledgeResidue(context.Context, identity.Principal, string, int, string) error {
	return nil
}
func (f fakeResetStatus) Submit(context.Context, identity.Principal, string, string, string, appreset.Placement) (appreset.Request, error) {
	return appreset.Request{}, nil
}
func (f fakeResetStatus) GetRequest(context.Context, identity.Principal, string) (appreset.Request, error) {
	return appreset.Request{}, nil
}
func (f fakeResetStatus) DecideRequest(context.Context, identity.Principal, string, bool) (appreset.Request, error) {
	return appreset.Request{}, nil
}
func (f fakeResetStatus) AbandonRequest(context.Context, identity.Principal, string, string) (appreset.Request, error) {
	return appreset.Request{}, nil
}

type runtimeAssignments struct {
	assignmentquery.Reader
	generation int
}

func (a runtimeAssignments) GetAssignment(_ context.Context, id string) (assignmentquery.Assignment, error) {
	return assignmentquery.Assignment{Assignment: campaign.Assignment{ID: id, CampaignID: "c1", TeamID: "team-1",
		ScenarioRevisionID: "sha256:abc12345", Generation: a.generation}}, nil
}

type fakeRuntimeJournal struct {
	placements map[string]string
	latest     map[string]reconcile.RuntimeOperation
	err        error
}

func (j fakeRuntimeJournal) Placement(_ context.Context, topology string) (string, time.Time, bool, error) {
	worker, ok := j.placements[topology]
	return worker, time.Unix(1700000000, 0).UTC(), ok, j.err
}
func (j fakeRuntimeJournal) FindLatest(_ context.Context, topology string) (*reconcile.RuntimeOperation, error) {
	if op, ok := j.latest[topology]; ok {
		return &op, nil
	}
	return nil, nil
}

func runtimeRequest(t *testing.T, s *Server) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("GET", "/v1/assignments/assign-1/runtime", nil)
	r.SetPathValue("assignment_id", "assign-1")
	w := httptest.NewRecorder()
	s.handleAssignmentRuntime(w, r)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return w.Code, body
}

func TestRuntimeViewTellsAnOperatorWhereAStuckEnvironmentIs(t *testing.T) {
	a := campaign.Assignment{ID: "assign-1", CampaignID: "c1", TeamID: "team-1", ScenarioRevisionID: "sha256:abc12345", Generation: 1}
	g0, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	g1, err := a.TopologyForGeneration(1)
	require.NoError(t, err)
	s := &Server{assignments: runtimeAssignments{generation: 1}, runtime: fakeRuntimeJournal{
		placements: map[string]string{g0: "worker-b"},
		latest: map[string]reconcile.RuntimeOperation{g0: {Topology: g0, Generation: 0, Intent: reconcile.RuntimeIntentSuspend,
			Status: reconcile.RuntimeStatusFailed, ExternalRef: "op-9", LastError: "lease_expired", Attempts: 4, OperationKey: "suspend:assign-1:0:2",
			InputDigest: "must-not-leave-the-server"}},
	}, resetter: fakeResetStatus{requests: []appreset.Request{{
		ID: "reset-1", Status: "running", OldGeneration: 0,
		CreatedAt: time.Unix(1700000000, 0).UTC(), UpdatedAt: time.Unix(1700000100, 0).UTC(),
	}}}}
	code, body := runtimeRequest(t, s)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "assign-1", body["assignment_id"])
	require.Equal(t, float64(1), body["generation"])
	reset := body["reset"].(map[string]any)
	require.Equal(t, "reset-1", reset["id"])
	require.Equal(t, "running", reset["status"])
	require.Equal(t, float64(0), reset["old_generation"])
	generations := body["generations"].([]any)
	require.Len(t, generations, 2)

	// Newest first. The current generation has not been placed or journaled yet.
	current := generations[0].(map[string]any)
	require.Equal(t, g1, current["topology"])
	require.Equal(t, float64(1), current["generation"])
	require.Nil(t, current["worker"])
	require.Nil(t, current["operation"])
	require.Equal(t, "not_started", current["diagnosis"])

	// The previous generation is what holds the reset up: which worker, which
	// run, why, and that the controller is submitting its cleanup again.
	stuck := generations[1].(map[string]any)
	require.Equal(t, g0, stuck["topology"])
	require.Equal(t, "worker-b", stuck["worker"])
	require.Equal(t, "retrying_cleanup", stuck["diagnosis"])
	operation := stuck["operation"].(map[string]any)
	require.Equal(t, map[string]any{"intent": "suspend", "status": "failed", "run_id": "op-9", "error_code": "lease_expired", "attempts": float64(4), "retries": float64(0)}, operation)
	require.NotContains(t, string(mustJSON(t, body)), "must-not-leave-the-server")
}

// A cleanup that has failed again and again is the one case an operator has
// to act on; the view says so and how many attempts already failed.
func TestRuntimeViewFlagsACleanupThatKeepsFailing(t *testing.T) {
	a := campaign.Assignment{ID: "assign-1", CampaignID: "c1", TeamID: "team-1", ScenarioRevisionID: "sha256:abc12345"}
	g0, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	s := &Server{assignments: runtimeAssignments{}, runtime: fakeRuntimeJournal{
		placements: map[string]string{g0: "worker-a"},
		latest: map[string]reconcile.RuntimeOperation{g0: {Topology: g0, Intent: reconcile.RuntimeIntentRebuild,
			Status: reconcile.RuntimeStatusPending, Retry: reconcile.ReleaseRetryAttention}},
	}}
	code, body := runtimeRequest(t, s)
	require.Equal(t, http.StatusOK, code)
	generation := body["generations"].([]any)[0].(map[string]any)
	require.Equal(t, "needs_recovery", generation["diagnosis"])
	require.Equal(t, float64(reconcile.ReleaseRetryAttention), generation["operation"].(map[string]any)["retries"])
}

func TestRuntimeViewFailsRatherThanShowingAPartialPicture(t *testing.T) {
	s := &Server{assignments: runtimeAssignments{}, runtime: fakeRuntimeJournal{err: errors.New("database down")}}
	r := httptest.NewRequest("GET", "/v1/assignments/assign-1/runtime", nil)
	r.SetPathValue("assignment_id", "assign-1")
	w := httptest.NewRecorder()
	s.handleAssignmentRuntime(w, r)
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.NotContains(t, w.Body.String(), "database down")
}

func TestRuntimeViewIsUnavailableWithoutAJournal(t *testing.T) {
	s := &Server{assignments: runtimeAssignments{}}
	r := httptest.NewRequest("GET", "/v1/assignments/assign-1/runtime", nil)
	r.SetPathValue("assignment_id", "assign-1")
	w := httptest.NewRecorder()
	s.handleAssignmentRuntime(w, r)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}

func runtimeAs(t *testing.T, s *Server, p identity.Principal) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest("GET", "/v1/assignments/assign-1/runtime", nil)
	r.SetPathValue("assignment_id", "assign-1")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	s.handleAssignmentRuntime(w, r)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), w.Body.String())
	return w.Code, body
}

func scoringReader(campaignID string) identity.Principal {
	return identity.Principal{Kind: identity.Service, SubjectID: "scorer", TokenID: "credential",
		Scopes: []string{"scoring:read"}, Bounds: identity.Bounds{CampaignID: campaignID}}
}

func TestScoringServiceSeesOnlyWhetherEachGenerationRan(t *testing.T) {
	a := campaign.Assignment{ID: "assign-1", CampaignID: "c1", TeamID: "team-1", ScenarioRevisionID: "sha256:abc12345", Generation: 2}
	g0, _ := a.TopologyForGeneration(0)
	g1, _ := a.TopologyForGeneration(1)
	s := &Server{assignments: runtimeAssignments{generation: 2}, runtime: fakeRuntimeJournal{
		placements: map[string]string{g0: "worker-b"},
		latest: map[string]reconcile.RuntimeOperation{g1: {Topology: g1, Generation: 1, Intent: reconcile.RuntimeIntentApply,
			Status: reconcile.RuntimeStatusFailed, ExternalRef: "op-secret", LastError: "boom"}},
	}, resetter: failingReset{}}
	code, body := runtimeAs(t, s, scoringReader("c1"))
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, map[string]any{"assignment_id": "assign-1", "generation": float64(2), "generations": []any{
		map[string]any{"generation": float64(2), "diagnosis": "not_started", "has_runtime": false},
		map[string]any{"generation": float64(1), "diagnosis": body["generations"].([]any)[1].(map[string]any)["diagnosis"], "has_runtime": true},
		map[string]any{"generation": float64(0), "diagnosis": "not_started", "has_runtime": true},
	}}, body)
	text := string(mustJSON(t, body))
	for _, leaked := range []string{"worker-b", "op-secret", "boom", g0, g1, "reset"} {
		require.NotContains(t, text, leaked)
	}
}

// A scoring service must not make the control plane list reset requests for it.
type failingReset struct{ fakeResetStatus }

func (failingReset) ListRequests(context.Context, identity.Principal, string) ([]appreset.Request, error) {
	panic("the reset lister must not be called for a scoring service")
}

func TestScoringServiceOfAnotherCampaignIsRefused(t *testing.T) {
	s := &Server{assignments: runtimeAssignments{}, runtime: fakeRuntimeJournal{}}
	code, body := runtimeAs(t, s, scoringReader("c2"))
	require.Equal(t, http.StatusForbidden, code, body)
	require.NotContains(t, body, "generations")
}

func TestAServiceWithoutScoringReadGetsNoRuntime(t *testing.T) {
	s := &Server{assignments: runtimeAssignments{}, runtime: fakeRuntimeJournal{}}
	p := scoringReader("c1")
	p.Scopes = []string{"analysis:observations:read"}
	code, _ := runtimeAs(t, s, p)
	require.Equal(t, http.StatusForbidden, code)
}
