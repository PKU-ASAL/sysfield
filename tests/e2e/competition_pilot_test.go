package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	sysboxadapter "github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/stretchr/testify/require"
)

const competitionPilotTimeout = 60 * time.Minute

type pilotAPI struct {
	t       *testing.T
	baseURL string
	admin   string
	client  *http.Client
	seq     int
}

type pilotRevision struct {
	ID string `json:"id"`
}

type pilotTeam struct {
	ID          string `json:"id"`
	AccessToken string `json:"access_token"`
}

type pilotConnection struct {
	ID           string `json:"id"`
	AssignmentID string `json:"assignment_id"`
	SandboxID    string `json:"sandbox_id"`
	State        string `json:"state"`
	ProfileToken string `json:"profile_token"`
}

type pilotSubmission struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

type pilotObservation struct {
	ID            string `json:"id"`
	Type          string `json:"type"`
	Status        string `json:"status"`
	ExternalRef   string `json:"external_ref,omitempty"`
	CorrelationID string `json:"correlation_id"`
}

func TestCompetitionPilotPublicAPILifecycle(t *testing.T) {
	if os.Getenv("CYBERFIELD_COMPETITION_E2E") != "1" {
		t.Skip("set CYBERFIELD_COMPETITION_E2E=1 for the real four-Sandbox pilot gate")
	}
	apiURL := strings.TrimRight(os.Getenv("CYBERFIELD_API_URL"), "/")
	adminToken := os.Getenv("CYBERFIELD_ADMIN_TOKEN")
	require.NotEmpty(t, apiURL)
	require.NotEmpty(t, adminToken)
	api := &pilotAPI{t: t, baseURL: apiURL, admin: adminToken, client: &http.Client{Timeout: 45 * time.Second}}

	ctx, cancel := context.WithTimeout(context.Background(), competitionPilotTimeout)
	defer cancel()
	runID := fmt.Sprintf("pilot-%d", time.Now().UnixNano())
	competitionID := runID
	teamIDs := []string{runID + "-team-a", runID + "-team-b"}
	challengeIDs := []string{runID + "-small", runID + "-mixed"}

	smallRevision := api.publishBundle(ctx, "test-small", filepath.Join("..", "..", "assets", "scenarios", "test-small"))
	mixedRevision := api.publishBundle(ctx, "test-mixed", filepath.Join("..", "..", "assets", "scenarios", "test-mixed"))

	var created competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions", map[string]any{"id": competitionID, "name": "CyberField pilot " + runID}, &created)
	require.Equal(t, competition.CompetitionDraft, created.State)
	require.Equal(t, int64(1), created.Version)

	teams := make(map[string]pilotTeam, 2)
	for _, teamID := range teamIDs {
		var team pilotTeam
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/teams", map[string]any{"id": teamID, "name": teamID}, &team)
		require.NotEmpty(t, team.AccessToken)
		teams[teamID] = team
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/teams", map[string]any{"id": teamID, "expected_version": 1}, nil)
	}
	for index, challengeID := range challengeIDs {
		revisionID := []string{smallRevision.ID, mixedRevision.ID}[index]
		lane := competition.PreparationLaneParallel
		if index == 1 {
			lane = competition.PreparationLaneSerialized
		}
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/challenges", map[string]any{"id": challengeID, "name": challengeID, "revision_id": revisionID, "preparation_lane": lane}, nil)
		api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/challenges", map[string]any{"id": challengeID, "expected_version": 1}, nil)
	}

	var frozen competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/freeze", map[string]any{"expected_version": 1}, &frozen)
	require.Equal(t, competition.CompetitionFrozen, frozen.State)
	require.Equal(t, int64(2), frozen.Version)

	preflight := api.waitPreflight(ctx, competitionID, frozen.Version)
	require.True(t, preflight.Passed(), "preflight checks: %+v", preflight.Checks)

	var preparation competition.Preparation
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/prepare", map[string]any{"expected_version": frozen.Version, "preflight_id": preflight.ID}, &preparation)
	require.Equal(t, 4, preparation.ExpectedItems)

	replaced := api.waitPreparationItem(ctx, competitionID, preparation.ID, func(item competition.PreparationItem) bool {
		return item.ChallengeID == challengeIDs[1] && item.Stage == competition.StageInitializing
	})
	oldSandboxID := replaced.SandboxID
	api.waitSandboxState(ctx, replaced.SandboxID, "initializing")
	require.NoError(t, destroyPilotTopology(ctx, api.client, os.Getenv("CYBERFIELD_SYSBOX_HEALTH_URL"), os.Getenv("CYBERFIELD_SYSBOX_TOKEN"), pilotTopologyName(replaced.SandboxID, replaced.SandboxGeneration), "pilot-fault-"+replaced.ID))
	replaced = api.waitExpectedPreparationFailure(ctx, competitionID, preparation.ID, replaced.ID)
	api.adminJSON(ctx, http.MethodPost, fmt.Sprintf("/v1/admin/competitions/%s/preparations/%s/items/%s/replace", url.PathEscape(competitionID), url.PathEscape(preparation.ID), url.PathEscape(replaced.ID)), nil, nil)

	view := api.waitReplacementPreparation(ctx, competitionID, preparation.ID, replaced.ID, func(view competition.PreparationView) bool {
		if len(view.Items) != 4 {
			return false
		}
		for _, item := range view.Items {
			if item.Stage != competition.StageReady || item.SandboxID == "" || item.SandboxGeneration < 1 {
				return false
			}
			if item.ID == replaced.ID && item.SandboxID == oldSandboxID {
				return false
			}
		}
		return true
	})
	require.Len(t, view.Items, 4)

	var ready competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/ready", map[string]any{"expected_version": preparation.FrozenVersion + 1, "preparation_id": preparation.ID}, &ready)
	require.Equal(t, competition.CompetitionReady, ready.State)
	var running competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/open", map[string]any{"expected_version": ready.Version}, &running)
	require.Equal(t, competition.CompetitionRunning, running.State)

	assignments := api.listAdminAssignments(ctx)
	owned := make([]competition.Assignment, 0, 4)
	for _, assignment := range assignments {
		if assignment.TeamID == teamIDs[0] || assignment.TeamID == teamIDs[1] {
			owned = append(owned, assignment)
		}
	}
	require.Len(t, owned, 4)
	for _, assignment := range owned {
		observations := api.listAssignmentObservations(ctx, assignment.ID)
		require.NotEmpty(t, observations, "assignment %s should expose observation metadata", assignment.ID)
		for _, item := range observations {
			require.NotEmpty(t, item.ID)
			require.NotEmpty(t, item.Type)
			require.NotEmpty(t, item.Status)
			require.NotEmpty(t, item.CorrelationID)
			require.NotContains(t, item.ExternalRef, "{")
		}
	}
	for _, teamID := range teamIDs {
		mine := api.listTeamAssignments(ctx, teams[teamID].AccessToken)
		require.Len(t, mine, 2)
		for _, assignment := range mine {
			require.Equal(t, teamID, assignment.TeamID)
		}
	}

	assignment := owned[0]
	teamToken := teams[assignment.TeamID].AccessToken
	connection := api.createConnection(ctx, assignment.ID, teamToken)
	profileToken := connection.ProfileToken
	connection = api.waitConnection(ctx, connection.ID, teamToken, "active")
	profile := api.downloadProfile(ctx, connection.ID, profileToken, teamToken, http.StatusOK)
	require.Contains(t, profile, "[Interface]")
	api.downloadProfile(ctx, connection.ID, profileToken, teamToken, http.StatusGone)

	rotated := api.rotateConnection(ctx, connection.ID, teamToken)
	rotatedProfileToken := rotated.ProfileToken
	rotated = api.waitConnection(ctx, rotated.ID, teamToken, "active")
	require.NotEqual(t, profileToken, rotatedProfileToken)
	rotatedProfile := api.downloadProfile(ctx, rotated.ID, rotatedProfileToken, teamToken, http.StatusOK)
	require.Contains(t, rotatedProfile, "AllowedIPs = ")
	api.downloadProfile(ctx, rotated.ID, rotatedProfileToken, teamToken, http.StatusGone)

	canary := readPilotCanary(t, ctx, assignment, smallRevision.ID, mixedRevision.ID)
	submission := api.submitCanary(ctx, assignment.ChallengeID, canary, teamToken)
	require.Equal(t, "accepted", submission.State)

	var ended competition.Competition
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/end", map[string]any{"expected_version": running.Version}, &ended)
	require.Equal(t, competition.CompetitionEnded, ended.State)
	api.waitAdminConnection(ctx, rotated.ID, "revoked")
	api.adminJSON(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/destroy", map[string]any{"expected_version": ended.Version}, nil)

	allSandboxIDs := []string{oldSandboxID}
	for _, item := range view.Items {
		allSandboxIDs = append(allSandboxIDs, item.SandboxID)
	}
	api.waitSandboxesDestroyed(ctx, allSandboxIDs)
	archived := api.archiveCompetition(ctx, competitionID, ended.Version)
	require.Equal(t, competition.CompetitionArchived, archived.State)
}

func TestDestroyPilotTopologyUsesAuthenticatedIdempotentSysboxRequest(t *testing.T) {
	t.Parallel()
	var method, path, authorization, idempotencyKey string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		path = r.URL.EscapedPath()
		authorization = r.Header.Get("Authorization")
		idempotencyKey = r.Header.Get("Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"run_id":"destroy-run"}`))
	}))
	defer server.Close()

	err := destroyPilotTopology(context.Background(), server.Client(), server.URL, "sysbox-token", "sandbox/a-g1", "pilot-fault-item-a")
	require.NoError(t, err)
	require.Equal(t, http.MethodPost, method)
	require.Equal(t, "/v1/topologies/sandbox%2Fa-g1/destroy", path)
	require.Equal(t, "Bearer sysbox-token", authorization)
	require.Equal(t, "pilot-fault-item-a", idempotencyKey)
}

func TestPilotTopologyNameMatchesCyberFieldSysboxProviderIdentity(t *testing.T) {
	t.Parallel()
	require.Equal(t, "cf-cfp-sandbox-a1-g2", pilotTopologyName("cfp-sandbox-a1", 2))
}

func pilotTopologyName(sandboxID string, generation int64) string {
	return fmt.Sprintf("cf-%s-g%d", sandboxID, generation)
}

func destroyPilotTopology(ctx context.Context, client *http.Client, baseURL, token, topology, idempotencyKey string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/v1/topologies/"+url.PathEscape(topology)+"/destroy", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("destroy Sysbox topology returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var result struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("decode Sysbox destroy response: %w", err)
	}
	if result.RunID == "" {
		return fmt.Errorf("Sysbox destroy response has no run_id")
	}
	return nil
}

func TestCompetitionPilotInfrastructureEvaluation(t *testing.T) {
	if os.Getenv("CYBERFIELD_COMPETITION_E2E") != "1" {
		t.Skip("set CYBERFIELD_COMPETITION_E2E=1 for the real pilot evaluation gate")
	}
	baseURL := os.Getenv("CYBERFIELD_SYSBOX_HEALTH_URL")
	token := os.Getenv("CYBERFIELD_SYSBOX_TOKEN")
	agentID := os.Getenv("CYBERFIELD_SYSBOX_AGENT_ID")
	client, err := sysboxadapter.NewEvaluationClient(baseURL, &http.Client{Timeout: 45 * time.Second}, token, agentID)
	require.NoError(t, err)
	for _, scenarioName := range []string{"test-small", "test-mixed"} {
		t.Run(scenarioName, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "scenarios", scenarioName, "topology.hcl"))
			require.NoError(t, err)
			revision, err := scenario.NewScenarioRevision(scenarioName, "sysbox", "topology.hcl", raw)
			require.NoError(t, err)
			rendered, err := scenario.RenderInstanceRevision(revision, netip.MustParsePrefix("10.254.254.0/24"))
			require.NoError(t, err)
			result, err := client.Evaluate(context.Background(), string(rendered.Content()))
			require.NoError(t, err)
			require.Equal(t, "ready", result.Decision, "%+v", result)
			require.Equal(t, int64(4), result.CPUOvercommitRatio)
			require.Equal(t, int64(32), result.AvailableCPU)
		})
	}
}

func (p *pilotAPI) publishBundle(ctx context.Context, scenarioID, directory string) pilotRevision {
	p.t.Helper()
	raw, _, err := scenario.BuildBundle(directory)
	require.NoError(p.t, err)
	var revision pilotRevision
	p.request(ctx, http.MethodPut, "/v1/scenarios/"+url.PathEscape(scenarioID)+"/revisions/bundle", p.admin, "application/gzip", raw, "", http.StatusCreated, &revision)
	require.NotEmpty(p.t, revision.ID)
	return revision
}

func (p *pilotAPI) adminJSON(ctx context.Context, method, path string, body, output any) {
	p.t.Helper()
	p.seq++
	p.jsonRequest(ctx, method, path, p.admin, body, fmt.Sprintf("pilot-admin-%d", p.seq), expectedStatus(method), output)
}

func (p *pilotAPI) teamJSON(ctx context.Context, method, path, token string, body, output any) {
	p.t.Helper()
	p.seq++
	p.jsonRequest(ctx, method, path, token, body, fmt.Sprintf("pilot-team-%d", p.seq), expectedStatus(method), output)
}

func (p *pilotAPI) submitCanary(ctx context.Context, challengeID, candidate, token string) pilotSubmission {
	p.t.Helper()
	p.seq++
	var result pilotSubmission
	p.jsonRequest(ctx, http.MethodPost, "/v1/me/challenges/"+url.PathEscape(challengeID)+"/submissions", token, map[string]any{"candidate": candidate}, fmt.Sprintf("pilot-team-%d", p.seq), http.StatusOK, &result)
	return result
}

func expectedStatus(method string) int {
	if method == http.MethodGet {
		return http.StatusOK
	}
	return http.StatusAccepted
}

func (p *pilotAPI) jsonRequest(ctx context.Context, method, path, token string, body any, key string, expected int, output any) {
	p.t.Helper()
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		require.NoError(p.t, err)
	}
	if strings.Contains(path, "/admin/teams") || strings.Contains(path, "/admin/challenges") || path == "/v1/admin/competitions" {
		expected = http.StatusCreated
	}
	p.request(ctx, method, path, token, "application/json", raw, key, expected, output)
}

func (p *pilotAPI) request(ctx context.Context, method, path, token, contentType string, body []byte, key string, expected int, output any) []byte {
	p.t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL+path, bytes.NewReader(body))
	require.NoError(p.t, err)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if key != "" && method != http.MethodGet {
		req.Header.Set("Idempotency-Key", key)
	}
	resp, err := p.client.Do(req)
	require.NoError(p.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	require.NoError(p.t, err)
	require.Equal(p.t, expected, resp.StatusCode, "%s %s: %s", method, path, strings.TrimSpace(string(raw)))
	if output != nil && expected >= 200 && expected < 300 {
		require.NoError(p.t, json.Unmarshal(raw, output), "%s", raw)
	}
	return raw
}

func (p *pilotAPI) waitPreflight(ctx context.Context, competitionID string, version int64) competition.PreflightReport {
	p.t.Helper()
	var last competition.PreflightReport
	for attempt := 0; ; attempt++ {
		p.seq++
		p.jsonRequest(ctx, http.MethodPost, "/v1/admin/competitions/"+url.PathEscape(competitionID)+"/preflight/run", p.admin, map[string]any{"expected_version": version}, fmt.Sprintf("pilot-preflight-%d", p.seq), http.StatusAccepted, &last)
		if last.Passed() {
			return last
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last preflight: %+v", last.Checks)
		case <-time.After(3 * time.Second):
		}
		if attempt >= 40 {
			require.FailNow(p.t, "preflight did not pass", "%+v", last.Checks)
		}
	}
}

func (p *pilotAPI) waitPreparation(ctx context.Context, competitionID, preparationID string, ready func(competition.PreparationView) bool) competition.PreparationView {
	p.t.Helper()
	var last competition.PreparationView
	for {
		p.jsonRequest(ctx, http.MethodGet, fmt.Sprintf("/v1/admin/competitions/%s/preparations/%s", url.PathEscape(competitionID), url.PathEscape(preparationID)), p.admin, nil, "", http.StatusOK, &last)
		for _, item := range last.Items {
			if item.Stage == competition.StageFailed {
				require.FailNow(p.t, "preparation item failed", "%s: %s: %s", item.ID, item.FailureClass, item.FailureMessage)
			}
		}
		if ready(last) {
			return last
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last preparation: %+v", last)
		case <-time.After(2 * time.Second):
		}
	}
}

func (p *pilotAPI) waitPreparationItem(ctx context.Context, competitionID, preparationID string, ready func(competition.PreparationItem) bool) competition.PreparationItem {
	p.t.Helper()
	for {
		var view competition.PreparationView
		p.jsonRequest(ctx, http.MethodGet, fmt.Sprintf("/v1/admin/competitions/%s/preparations/%s", url.PathEscape(competitionID), url.PathEscape(preparationID)), p.admin, nil, "", http.StatusOK, &view)
		for _, item := range view.Items {
			if item.Stage == competition.StageFailed {
				require.FailNow(p.t, "preparation item failed before fault injection", "%s: %s: %s", item.ID, item.FailureClass, item.FailureMessage)
			}
			if ready(item) {
				return item
			}
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last preparation: %+v", view)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (p *pilotAPI) waitExpectedPreparationFailure(ctx context.Context, competitionID, preparationID, itemID string) competition.PreparationItem {
	p.t.Helper()
	for {
		var view competition.PreparationView
		p.jsonRequest(ctx, http.MethodGet, fmt.Sprintf("/v1/admin/competitions/%s/preparations/%s", url.PathEscape(competitionID), url.PathEscape(preparationID)), p.admin, nil, "", http.StatusOK, &view)
		for _, item := range view.Items {
			if item.ID == itemID && item.Stage == competition.StageFailed {
				return item
			}
			if item.ID != itemID && item.Stage == competition.StageFailed {
				require.FailNow(p.t, "unexpected preparation item failed", "%s: %s: %s", item.ID, item.FailureClass, item.FailureMessage)
			}
			if item.ID == itemID && item.Stage == competition.StageReady {
				require.FailNow(p.t, "fault injection did not fail target item", item.ID)
			}
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last preparation: %+v", view)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (p *pilotAPI) waitReplacementPreparation(ctx context.Context, competitionID, preparationID, replacedItemID string, ready func(competition.PreparationView) bool) competition.PreparationView {
	p.t.Helper()
	for {
		var view competition.PreparationView
		p.jsonRequest(ctx, http.MethodGet, fmt.Sprintf("/v1/admin/competitions/%s/preparations/%s", url.PathEscape(competitionID), url.PathEscape(preparationID)), p.admin, nil, "", http.StatusOK, &view)
		for _, item := range view.Items {
			if item.Stage == competition.StageFailed && (item.ID != replacedItemID || item.Attempt > 1) {
				require.FailNow(p.t, "preparation item failed", "%s: %s: %s", item.ID, item.FailureClass, item.FailureMessage)
			}
		}
		if ready(view) {
			return view
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last preparation: %+v", view)
		case <-time.After(2 * time.Second):
		}
	}
}

func (p *pilotAPI) listAdminAssignments(ctx context.Context) []competition.Assignment {
	p.t.Helper()
	var response struct {
		Assignments []competition.Assignment `json:"assignments"`
	}
	p.jsonRequest(ctx, http.MethodGet, "/v1/admin/assignments", p.admin, nil, "", http.StatusOK, &response)
	return response.Assignments
}

func (p *pilotAPI) listTeamAssignments(ctx context.Context, token string) []competition.Assignment {
	p.t.Helper()
	var response struct {
		Assignments []competition.Assignment `json:"assignments"`
	}
	p.jsonRequest(ctx, http.MethodGet, "/v1/me/assignments", token, nil, "", http.StatusOK, &response)
	return response.Assignments
}

func (p *pilotAPI) listAssignmentObservations(ctx context.Context, assignmentID string) []pilotObservation {
	p.t.Helper()
	var response struct {
		Observations []pilotObservation `json:"observations"`
	}
	p.jsonRequest(ctx, http.MethodGet, "/v1/admin/assignments/"+url.PathEscape(assignmentID)+"/observations", p.admin, nil, "", http.StatusOK, &response)
	return response.Observations
}

func (p *pilotAPI) createConnection(ctx context.Context, assignmentID, token string) pilotConnection {
	p.t.Helper()
	var result pilotConnection
	p.teamJSON(ctx, http.MethodPost, "/v1/assignments/"+url.PathEscape(assignmentID)+"/connection", token, nil, &result)
	require.NotEmpty(p.t, result.ProfileToken)
	return result
}

func (p *pilotAPI) rotateConnection(ctx context.Context, connectionID, token string) pilotConnection {
	p.t.Helper()
	var result pilotConnection
	p.teamJSON(ctx, http.MethodPost, "/v1/connections/"+url.PathEscape(connectionID)+"/rotate", token, nil, &result)
	require.NotEmpty(p.t, result.ProfileToken)
	return result
}

func (p *pilotAPI) waitConnection(ctx context.Context, connectionID, token, state string) pilotConnection {
	p.t.Helper()
	var last pilotConnection
	for {
		p.jsonRequest(ctx, http.MethodGet, "/v1/connections/"+url.PathEscape(connectionID), token, nil, "", http.StatusOK, &last)
		if last.State == state {
			return last
		}
		if last.State == "failed" {
			require.FailNow(p.t, "connection failed", connectionID)
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "last connection: %+v", last)
		case <-time.After(time.Second):
		}
	}
}

func (p *pilotAPI) waitAdminConnection(ctx context.Context, connectionID, state string) pilotConnection {
	p.t.Helper()
	for {
		var response struct {
			Connections []pilotConnection `json:"connections"`
		}
		p.jsonRequest(ctx, http.MethodGet, "/v1/admin/connections", p.admin, nil, "", http.StatusOK, &response)
		for _, connection := range response.Connections {
			if connection.ID != connectionID {
				continue
			}
			if connection.State == state {
				return connection
			}
			if connection.State == "failed" {
				require.FailNow(p.t, "connection failed", connectionID)
			}
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "connection %s did not reach %s", connectionID, state)
		case <-time.After(time.Second):
		}
	}
}

func (p *pilotAPI) downloadProfile(ctx context.Context, connectionID, profileToken, teamToken string, expected int) string {
	p.t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+"/v1/connections/"+url.PathEscape(connectionID)+"/profile", nil)
	require.NoError(p.t, err)
	req.Header.Set("Authorization", "Bearer "+teamToken)
	req.Header.Set("X-CyberField-Profile-Token", profileToken)
	resp, err := p.client.Do(req)
	require.NoError(p.t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	require.NoError(p.t, err)
	require.Equal(p.t, expected, resp.StatusCode, "%s", raw)
	return string(raw)
}

func (p *pilotAPI) waitSandboxesDestroyed(ctx context.Context, sandboxIDs []string) {
	p.t.Helper()
	ids := append([]string(nil), sandboxIDs...)
	sort.Strings(ids)
	for {
		remaining := 0
		for _, id := range ids {
			var box struct {
				State string `json:"state"`
			}
			p.jsonRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(id), p.admin, nil, "", http.StatusOK, &box)
			if box.State != "destroyed" {
				remaining++
			}
		}
		if remaining == 0 {
			return
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "%d Sandboxes not destroyed", remaining)
		case <-time.After(2 * time.Second):
		}
	}
}

// archiveCompetition archives the competition with metadata scrub, retrying on
// 409 conflict until the asynchronous sandbox and network-lease cleanup has
// converged. The destroy workflow marks a sandbox "destroyed" before its
// network lease transitions to "cooling", so a single archive attempt can race
// that transition and return ErrCompetitionNotReady.
func (p *pilotAPI) archiveCompetition(ctx context.Context, competitionID string, expectedVersion int64) competition.Competition {
	p.t.Helper()
	path := "/v1/admin/competitions/" + url.PathEscape(competitionID) + "/archive"
	raw := []byte(fmt.Sprintf(`{"expected_version":%d,"clean":true}`, expectedVersion))
	deadline := time.Now().Add(90 * time.Second)
	for {
		p.seq++
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.baseURL+path, bytes.NewReader(raw))
		require.NoError(p.t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+p.admin)
		req.Header.Set("Idempotency-Key", fmt.Sprintf("pilot-admin-%d", p.seq))
		resp, err := p.client.Do(req)
		require.NoError(p.t, err)
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if resp.StatusCode == http.StatusAccepted {
			var archived competition.Competition
			require.NoError(p.t, json.Unmarshal(body, &archived))
			return archived
		}
		require.Equal(p.t, http.StatusConflict, resp.StatusCode, "POST %s: %s", path, strings.TrimSpace(string(body)))
		if time.Now().After(deadline) {
			p.t.Fatalf("competition %s did not become archive-ready within 90s: %s", competitionID, strings.TrimSpace(string(body)))
		}
		time.Sleep(2 * time.Second)
	}
}

func (p *pilotAPI) waitSandboxState(ctx context.Context, sandboxID, expected string) {
	p.t.Helper()
	for {
		var box struct {
			State string `json:"state"`
		}
		p.jsonRequest(ctx, http.MethodGet, "/v1/sandboxes/"+url.PathEscape(sandboxID), p.admin, nil, "", http.StatusOK, &box)
		if box.State == expected {
			return
		}
		if box.State == "quarantined" || box.State == "destroying" || box.State == "destroy_failed" || box.State == "destroyed" {
			require.FailNow(p.t, "Sandbox reached terminal state before fault injection", "%s: %s", sandboxID, box.State)
		}
		select {
		case <-ctx.Done():
			require.NoError(p.t, ctx.Err(), "Sandbox %s last state: %s", sandboxID, box.State)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func readPilotCanary(t *testing.T, ctx context.Context, assignment competition.Assignment, smallRevision, mixedRevision string) string {
	t.Helper()
	baseURL := os.Getenv("CYBERFIELD_SYSBOX_HEALTH_URL")
	token := os.Getenv("CYBERFIELD_SYSBOX_TOKEN")
	require.NotEmpty(t, baseURL)
	require.NotEmpty(t, token)
	executor, err := sysboxadapter.NewGuestExecutor(baseURL, &http.Client{Timeout: 45 * time.Second}, token, 500*time.Millisecond, 1200)
	require.NoError(t, err)
	node := "application"
	if strings.Contains(assignment.ChallengeID, "mixed") {
		node = "api"
	}
	_ = smallRevision
	_ = mixedRevision
	result, err := executor.Exec(ctx, pilotTopologyName(assignment.SandboxID, assignment.SandboxGeneration), node, initialization.GuestExecutionRequest{Argv: []string{"cat", "/tmp/cyberfield/canary"}, TimeoutSeconds: 30})
	require.NoError(t, err)
	require.Equal(t, 0, result.ExitCode, "%s", result.Stderr)
	canary := strings.TrimSpace(string(result.Stdout))
	require.NotEmpty(t, canary)
	return canary
}
