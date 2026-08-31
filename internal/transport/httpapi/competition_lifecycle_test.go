package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

type lifecycleStub struct {
	created          competition.Competition
	creates          int
	kind             competition.CompetitionKind
	discardedID      string
	discardedVersion int64
}

func (s *lifecycleStub) Get(context.Context, string) (competition.Competition, error) {
	return s.created, nil
}
func (s *lifecycleStub) List(context.Context) ([]competition.Competition, error) {
	return []competition.Competition{s.created}, nil
}
func (*lifecycleStub) GetPreparationView(context.Context, string, string) (competition.PreparationView, error) {
	return competition.PreparationView{}, nil
}
func (*lifecycleStub) GetPreparationByCompetition(context.Context, string) (competition.Preparation, error) {
	return competition.Preparation{ID: "prep-c1", CompetitionID: "c1", FrozenVersion: 2, State: competition.PreparationRunning, Version: 3, PreflightID: "preflight-c1", ExpectedItems: 1}, nil
}
func (*lifecycleStub) RequestReplacement(context.Context, string, string, string) error { return nil }

func (s *lifecycleStub) Create(_ context.Context, id, name string, kind competition.CompetitionKind) (competition.Competition, error) {
	c, err := competition.NewCompetition(id, name, time.Now().UTC())
	c.Kind = kind
	s.created = c
	s.creates++
	s.kind = kind
	return c, err
}

type lifecycleIdempotencyStub struct{ results map[string]json.RawMessage }

type preflightRunnerStub struct {
	calls  int
	report competition.PreflightReport
}

func (s *preflightRunnerStub) Run(context.Context, string, int64) (competition.PreflightReport, error) {
	s.calls++
	return s.report, nil
}

type abortLifecycleStub struct {
	abortCommand competition.AbortPreparationCommand
	retryCommand competition.RetryPreparationAbortCommand
	metadata     []competition.AuditMetadata
}

func (s *abortLifecycleStub) AbortPreparation(ctx context.Context, command competition.AbortPreparationCommand) (competition.AbortPreparationResult, error) {
	s.abortCommand = command
	metadata, _ := competition.AuditMetadataFromContext(ctx)
	s.metadata = append(s.metadata, metadata)
	return competition.AbortPreparationResult{Operation: competition.PreparationAbortOperation{ID: "abort:" + command.PreparationID, State: competition.PreparationAbortRunning}}, nil
}
func (s *abortLifecycleStub) RetryPreparationAbort(ctx context.Context, command competition.RetryPreparationAbortCommand) (competition.AbortPreparationResult, error) {
	s.retryCommand = command
	metadata, _ := competition.AuditMetadataFromContext(ctx)
	s.metadata = append(s.metadata, metadata)
	return competition.AbortPreparationResult{Operation: competition.PreparationAbortOperation{ID: command.OperationID, State: competition.PreparationAbortRunning}}, nil
}
func (*abortLifecycleStub) GetPreparationAbortStatus(context.Context, string, string, string) (competition.PreparationAbortStatus, error) {
	return competition.PreparationAbortStatus{Operation: competition.PreparationAbortOperation{ID: "abort:preparation-a", State: competition.PreparationAbortRunning}}, nil
}

func (s *lifecycleIdempotencyStub) GetCompetitionCommand(_ context.Context, action, subject, key string) (json.RawMessage, bool, error) {
	result, ok := s.results[action+"\x00"+subject+"\x00"+key]
	return result, ok, nil
}

func (s *lifecycleIdempotencyStub) SaveCompetitionCommand(_ context.Context, action, subject, key string, result json.RawMessage) error {
	if s.results == nil {
		s.results = make(map[string]json.RawMessage)
	}
	s.results[action+"\x00"+subject+"\x00"+key] = append(json.RawMessage(nil), result...)
	return nil
}
func (s *lifecycleStub) Freeze(_ context.Context, _ string, _ int64) (competition.Competition, error) {
	c := s.created
	_ = c.Freeze(time.Now().UTC())
	return c, nil
}
func (*lifecycleStub) AddTeam(context.Context, string, string, int64) error      { return nil }
func (*lifecycleStub) AddChallenge(context.Context, string, string, int64) error { return nil }
func (*lifecycleStub) SavePreflight(context.Context, string, competition.PreflightReport) error {
	return nil
}
func (*lifecycleStub) BeginPreparation(context.Context, string, int64, string) (competition.Preparation, error) {
	return competition.Preparation{}, nil
}
func (*lifecycleStub) MarkPreparationReady(context.Context, string, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) Open(context.Context, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) End(context.Context, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) Destroy(context.Context, string, int64) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (*lifecycleStub) Archive(context.Context, string, int64, bool) (competition.Competition, error) {
	return competition.Competition{}, nil
}
func (s *lifecycleStub) Discard(_ context.Context, id string, version int64) (competition.Competition, error) {
	s.discardedID = id
	s.discardedVersion = version
	return s.created, nil
}

func TestCompetitionLifecycleAPIRequiresAdminAndIdempotency(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"trial","name":"Trial"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.Contains(t, response.Body.String(), "Idempotency-Key")

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"trial","name":"Trial"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "create-trial")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/trial/freeze", strings.NewReader(`{"expected_version":1}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "freeze-trial")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
}

func TestPreparationAbortAndRetryAPIForwardAtomicCommands(t *testing.T) {
	aborts := &abortLifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionAbort: aborts, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/competition-a/preparations/preparation-a/abort", strings.NewReader(`{"expected_competition_version":3,"expected_preparation_version":2,"reason":"operator cancelled"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "abort-once")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, "competition-a", aborts.abortCommand.CompetitionID)
	require.Equal(t, "preparation-a", aborts.abortCommand.PreparationID)
	require.Equal(t, int64(3), aborts.abortCommand.ExpectedCompetitionVersion)
	require.Equal(t, int64(2), aborts.abortCommand.ExpectedPreparationVersion)
	require.Equal(t, "abort-once", aborts.abortCommand.IdempotencyKey)
	require.Equal(t, competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort", ResourceType: "preparation", ResourceID: "preparation-a"}, aborts.metadata[0])

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/competition-a/preparations/preparation-a/abort/retry", strings.NewReader(`{"operation_id":"abort:preparation-a","expected_competition_version":4,"expected_preparation_version":3,"expected_operation_version":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "retry-once")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, "abort:preparation-a", aborts.retryCommand.OperationID)
	require.Equal(t, int64(2), aborts.retryCommand.ExpectedOperationVersion)
	require.Equal(t, competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "competition.preparation.abort.retry", ResourceType: "preparation", ResourceID: "preparation-a"}, aborts.metadata[1])

	request = httptest.NewRequest(http.MethodGet, "/v1/admin/competitions/competition-a/preparations/preparation-a/abort/abort:preparation-a", nil)
	request.Header.Set("Authorization", "Bearer admin")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var status competition.PreparationAbortStatus
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &status))
	require.Equal(t, "abort:preparation-a", status.Operation.ID)
}

func TestPreparationAbortAPIRejectsOversizedReasonBeforeMutation(t *testing.T) {
	aborts := &abortLifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionAbort: aborts, AdminToken: "admin"})
	body := fmt.Sprintf(`{"expected_competition_version":3,"expected_preparation_version":2,"reason":%q}`, strings.Repeat("x", competition.MaxAbortReasonBytes+1))
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/c/preparations/p/abort", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "abort-too-long")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.Empty(t, aborts.abortCommand.CompetitionID)
}

func TestCompetitionCreateReplayDoesNotRunMutationAgain(t *testing.T) {
	stub := &lifecycleStub{}
	idempotency := &lifecycleIdempotencyStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub,
		CompetitionIdempotency: idempotency, AdminToken: "admin",
	})

	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"trial","name":"Trial"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer admin")
		r.Header.Set("Idempotency-Key", "create-trial")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response
	}

	first := request()
	second := request()
	require.Equal(t, http.StatusCreated, first.Code, first.Body.String())
	require.Equal(t, http.StatusCreated, second.Code, second.Body.String())
	require.JSONEq(t, first.Body.String(), second.Body.String())
	require.Equal(t, 1, stub.creates)
}

func TestCreateCompetitionDefaultsKind(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"c1","name":"c1"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "create-c1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.Equal(t, competition.CompetitionKindCompetition, stub.kind)
}

func TestCreateCompetitionPassesThroughTrialKind(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"c1","name":"c1","kind":"trial"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "create-c1-trial")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.Equal(t, competition.CompetitionKindTrial, stub.kind)
}

func TestCreateCompetitionRejectsInvalidKind(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions", strings.NewReader(`{"id":"c1","name":"c1","kind":"bogus"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "create-c1-bogus")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
	require.Zero(t, stub.creates)
}

func TestCompetitionLifecycleRoutesRemainAPIOnlyAndIdempotent(t *testing.T) {
	stub := &lifecycleStub{}
	runner := &preflightRunnerStub{report: competition.PreflightReport{ID: "preflight-pilot-v2", FrozenVersion: 2, Checks: []competition.PreflightCheck{{Name: "capacity", State: "passed"}}}}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, CompetitionPreflight: runner, CompetitionIdempotency: &lifecycleIdempotencyStub{}, AdminToken: "admin"})
	tests := []struct {
		path, body string
		status     int
	}{
		{"/v1/admin/competitions", `{"id":"pilot","name":"Pilot"}`, http.StatusCreated},
		{"/v1/admin/competitions/pilot/teams", `{"id":"team-a","expected_version":1}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/challenges", `{"id":"challenge-a","expected_version":1}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/freeze", `{"expected_version":1}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/preflight/run", `{"expected_version":2}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/prepare", `{"expected_version":2,"preflight_id":"preflight-pilot-v2"}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/ready", `{"expected_version":3,"preparation_id":"prep-pilot-2"}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/open", `{"expected_version":4}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/end", `{"expected_version":5}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/destroy", `{"expected_version":6}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/archive", `{"expected_version":6,"clean":true}`, http.StatusAccepted},
		{"/v1/admin/competitions/pilot/discard", `{"expected_version":1}`, http.StatusAccepted},
	}
	for i, test := range tests {
		request := httptest.NewRequest(http.MethodPost, test.path, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer admin")
		request.Header.Set("Idempotency-Key", fmt.Sprintf("step-%d", i))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, test.status, response.Code, "%s: %s", test.path, response.Body.String())
	}
}

func TestDiscardCompetition(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/c1/discard", strings.NewReader(`{"expected_version":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "discard-c1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, "c1", stub.discardedID)
	require.Equal(t, int64(2), stub.discardedVersion)
}

func TestGetCompetitionPreparation(t *testing.T) {
	stub := &lifecycleStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodGet, "/v1/admin/competitions/c1/preparation", nil)
	request.Header.Set("Authorization", "Bearer admin")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	var p competition.Preparation
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &p))
	require.Equal(t, "prep-c1", p.ID)
	require.Equal(t, "c1", p.CompetitionID)
	require.Equal(t, competition.PreparationRunning, p.State)
}

func TestComputedPreflightAPIDoesNotAcceptUploadedReport(t *testing.T) {
	stub := &lifecycleStub{}
	runner := &preflightRunnerStub{report: competition.PreflightReport{ID: "preflight-pilot-v2", FrozenVersion: 2, Checks: []competition.PreflightCheck{{Name: "capacity", State: "passed"}}}}
	handler := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, CompetitionLifecycle: stub, CompetitionPreflight: runner, CompetitionIdempotency: &lifecycleIdempotencyStub{}, AdminToken: "admin"})

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/pilot/preflight/run", strings.NewReader(`{"expected_version":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "preflight-run")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, 1, runner.calls)
	require.Contains(t, response.Body.String(), "preflight-pilot-v2")

	request = httptest.NewRequest(http.MethodPost, "/v1/admin/competitions/pilot/preflight/run", strings.NewReader(`{"expected_version":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Idempotency-Key", "preflight-run")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
	require.Equal(t, 1, runner.calls, "idempotency replay must not recollect evidence")
}
