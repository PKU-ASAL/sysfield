package httpapi_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

type competitionRepositoryStub struct {
	team        competition.Team
	assignment  competition.Assignment
	connection  access.Connection
	competition competition.Competition
	audits      []competition.AuditMetadata
	rotatedHash []byte
}

type observationRepositoryStub struct {
	items []observation.Source
}

func (s *observationRepositoryStub) UpsertObservationSource(_ context.Context, source observation.Source) error {
	s.items = append(s.items, source)
	return nil
}

func (s *observationRepositoryStub) GetObservationSource(_ context.Context, id string) (observation.Source, error) {
	for _, item := range s.items {
		if item.ID == id {
			return item, nil
		}
	}
	return observation.Source{}, sandbox.ErrNotFound
}

func (s *observationRepositoryStub) ListObservationSources(_ context.Context, competitionID string) ([]observation.Source, error) {
	out := make([]observation.Source, 0, len(s.items))
	for _, item := range s.items {
		if item.CompetitionID == competitionID {
			out = append(out, item)
		}
	}
	return out, nil
}

type observationManifestStub struct {
	raw []byte
	err error
}

func (s observationManifestStub) GetRevisionObservationManifest(context.Context, string) ([]byte, error) {
	return append([]byte(nil), s.raw...), s.err
}

func (s *competitionRepositoryStub) GetCompetitionForAssignment(_ context.Context, id string) (competition.Competition, error) {
	if id != s.assignment.ID {
		return competition.Competition{}, sandbox.ErrNotFound
	}
	return s.competition, nil
}

func (s *competitionRepositoryStub) CreateTeam(ctx context.Context, _ competition.Team) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) GetTeamByTokenHash(_ context.Context, hash []byte) (competition.Team, error) {
	if string(hash) != string(s.team.TokenHash) {
		return competition.Team{}, sandbox.ErrNotFound
	}
	return s.team, nil
}
func (s *competitionRepositoryStub) UpdateTeamTokenHash(ctx context.Context, _ string, hash []byte) error {
	s.captureAudit(ctx)
	s.rotatedHash = append([]byte(nil), hash...)
	return nil
}
func (s *competitionRepositoryStub) CreateChallenge(ctx context.Context, _ competition.Challenge) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) CreateAssignment(ctx context.Context, assignment competition.Assignment) error {
	s.captureAudit(ctx)
	s.assignment = assignment
	s.assignment.CreatedAt = time.Now().UTC()
	return nil
}
func (s *competitionRepositoryStub) GetAssignment(_ context.Context, id string) (competition.Assignment, error) {
	if id != s.assignment.ID {
		return competition.Assignment{}, sandbox.ErrNotFound
	}
	return s.assignment, nil
}
func (s *competitionRepositoryStub) ListAssignments(context.Context) ([]competition.Assignment, error) {
	return []competition.Assignment{s.assignment}, nil
}
func (s *competitionRepositoryStub) ListAssignmentsByCompetition(_ context.Context, competitionID string) ([]competition.Assignment, error) {
	if competitionID != s.competition.ID {
		return nil, nil
	}
	return []competition.Assignment{s.assignment}, nil
}
func (s *competitionRepositoryStub) CreateConnection(ctx context.Context, _ access.Connection) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) GetConnection(_ context.Context, id string) (access.Connection, error) {
	if id != s.connection.ID {
		return access.Connection{}, sandbox.ErrNotFound
	}
	return s.connection, nil
}
func (s *competitionRepositoryStub) GetConnectionByAssignment(_ context.Context, id string) (access.Connection, error) {
	if id != s.assignment.ID {
		return access.Connection{}, sandbox.ErrNotFound
	}
	return s.connection, nil
}
func (s *competitionRepositoryStub) UpdateConnection(ctx context.Context, _ access.Connection, _ int64) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) ListConnections(context.Context) ([]access.Connection, error) {
	return []access.Connection{s.connection}, nil
}
func (*competitionRepositoryStub) AppendAuditEvent(context.Context, string, string, string, string, string) error {
	return nil
}

func (s *competitionRepositoryStub) captureAudit(ctx context.Context) {
	if metadata, ok := competition.AuditMetadataFromContext(ctx); ok {
		s.audits = append(s.audits, metadata)
	}
}

type connectionManagerStub struct {
	connection access.Connection
	retried    bool
	revoked    bool
	audits     []competition.AuditMetadata
	createKey  string
	rotateKey  string
	retryKey   string
}

func (s *connectionManagerStub) Create(ctx context.Context, _, key string) (access.ConnectionResult, error) {
	s.captureAudit(ctx)
	s.createKey = key
	return access.ConnectionResult{Connection: s.connection, Token: "profile-token"}, nil
}
func (s *connectionManagerStub) Rotate(ctx context.Context, _, key string) (access.ConnectionResult, error) {
	s.captureAudit(ctx)
	s.rotateKey = key
	return access.ConnectionResult{Connection: s.connection, Token: "rotated-profile-token"}, nil
}

func (s *connectionManagerStub) captureAudit(ctx context.Context) {
	if metadata, ok := competition.AuditMetadataFromContext(ctx); ok {
		s.audits = append(s.audits, metadata)
	}
}

type accessProfileStoreStub struct {
	wantLease string
	wantToken string
	profile   string
	consumed  bool
}

func (*accessProfileStoreStub) PutAccessProfile(context.Context, string, string, string, time.Time) error {
	return nil
}
func (s *accessProfileStoreStub) ConsumeAccessProfile(_ context.Context, lease, token string, _ time.Time) (string, error) {
	if s.consumed || lease != s.wantLease || token != s.wantToken {
		return "", sandbox.ErrNotFound
	}
	s.consumed = true
	return s.profile, nil
}
func (*accessProfileStoreStub) DiscardAccessProfile(context.Context, string) error { return nil }

func TestSecretBearingJSONResponsesAreNotCacheable(t *testing.T) {
	handler, _, token := competitionServer(t)

	teamBody, err := json.Marshal(map[string]string{"id": "team-new", "name": "Team New"})
	require.NoError(t, err)
	tests := []struct {
		name, path, bearer string
		body               []byte
	}{
		{name: "team access token", path: "/v1/admin/teams", bearer: "admin-secret", body: teamBody},
		{name: "connection profile token", path: "/v1/assignments/assignment-a/connection", bearer: token},
		{name: "rotated profile token", path: "/v1/connections/connection-a/rotate", bearer: token},
		{name: "admin retry profile token", path: "/v1/admin/connections/connection-a/retry", bearer: "admin-secret"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, bytes.NewReader(test.body))
			request.Header.Set("Authorization", "Bearer "+test.bearer)
			request.Header.Set("Idempotency-Key", "request-a")
			if len(test.body) > 0 {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Contains(t, []int{http.StatusCreated, http.StatusAccepted}, response.Code, response.Body.String())
			require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
			require.Equal(t, "no-cache", response.Header().Get("Pragma"))
			require.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))
		})
	}
}

func TestConnectionMutationsRequireAndForwardIdempotencyKey(t *testing.T) {
	handler, manager, token := competitionServer(t)
	for _, test := range []struct{ name, path, bearer string }{
		{name: "create", path: "/v1/assignments/assignment-a/connection", bearer: token},
		{name: "rotate", path: "/v1/connections/connection-a/rotate", bearer: token},
		{name: "retry", path: "/v1/admin/connections/connection-a/retry", bearer: "admin-secret"},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, test.path, nil)
			request.Header.Set("Authorization", "Bearer "+test.bearer)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Equal(t, http.StatusBadRequest, response.Code)

			request = httptest.NewRequest(http.MethodPost, test.path, nil)
			request.Header.Set("Authorization", "Bearer "+test.bearer)
			request.Header.Set("Idempotency-Key", "stable-request")
			response = httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
		})
	}
	require.Equal(t, "stable-request", manager.createKey)
	require.Equal(t, "stable-request", manager.rotateKey)
	require.Equal(t, "stable-request", manager.retryKey)
}

func TestParticipantConnectionRequiresRunningCompetition(t *testing.T) {
	handler, manager, repository, token := competitionServerComponents(t, nil)
	repository.competition.State = competition.CompetitionReady
	request := httptest.NewRequest(http.MethodPost, "/v1/assignments/assignment-a/connection", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "before-open")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusConflict, response.Code, response.Body.String())
	require.Empty(t, manager.createKey)
}

func TestParticipantListsOnlyOwnedRunningAssignments(t *testing.T) {
	handler, _, _, token := competitionServerComponents(t, nil)
	request := httptest.NewRequest(http.MethodGet, "/v1/me/assignments", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"id":"assignment-a"`)
}

func TestConnectionProfileIsConsumedByPOSTHeaderAndNotCacheable(t *testing.T) {
	profiles := &accessProfileStoreStub{wantLease: "lease-a", wantToken: "one-time-token", profile: "[Interface]\nPrivateKey = secret\n"}
	handler, _, token := competitionServerWithProfiles(t, profiles)
	request := httptest.NewRequest(http.MethodPost, "/v1/connections/connection-a/profile", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-CyberField-Profile-Token", "one-time-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, profiles.profile, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, "no-cache", response.Header().Get("Pragma"))
	require.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))

	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request.Clone(request.Context()))
	require.Equal(t, http.StatusGone, response.Code)
}

func TestConnectionProfilePOSTRequiresTokenHeader(t *testing.T) {
	profiles := &accessProfileStoreStub{wantLease: "lease-a", wantToken: "one-time-token", profile: "profile"}
	handler, _, token := competitionServerWithProfiles(t, profiles)
	request := httptest.NewRequest(http.MethodPost, "/v1/connections/connection-a/profile", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
	require.False(t, profiles.consumed)
}

func TestConnectionProfileFailsClosedWithoutEncryptedProfileStore(t *testing.T) {
	handler, _, token := competitionServerWithProfiles(t, nil)
	request := httptest.NewRequest(http.MethodPost, "/v1/connections/connection-a/profile", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("X-CyberField-Profile-Token", "one-time-token")
	response := httptest.NewRecorder()

	require.NotPanics(t, func() { handler.ServeHTTP(response, request) })
	require.Equal(t, http.StatusInternalServerError, response.Code)
	require.Contains(t, response.Body.String(), "internal_error")
}

func TestLegacyConnectionProfileGETRemainsOneTimeAndNotCacheable(t *testing.T) {
	profiles := &accessProfileStoreStub{wantLease: "lease-a", wantToken: "legacy-token", profile: "profile"}
	handler, _, token := competitionServerWithProfiles(t, profiles)
	request := httptest.NewRequest(http.MethodGet, "/v1/connections/connection-a/profile/legacy-token", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	require.Equal(t, "no-cache", response.Header().Get("Pragma"))
	require.Equal(t, "no-referrer", response.Header().Get("Referrer-Policy"))
}

func TestLowLevelProfilePOSTIsAdminOnlyAndRequiresTokenHeader(t *testing.T) {
	handler, _, _ := competitionServer(t)
	request := httptest.NewRequest(http.MethodPost, "/v1/access-leases/lease-a/profile", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusUnauthorized, response.Code)

	request = httptest.NewRequest(http.MethodPost, "/v1/access-leases/lease-a/profile", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusBadRequest, response.Code)
}
func (s *connectionManagerStub) Retry(ctx context.Context, _, key string) (access.ConnectionResult, error) {
	s.captureAudit(ctx)
	s.retried = true
	s.retryKey = key
	return access.ConnectionResult{Connection: s.connection, Token: "replacement-token"}, nil
}
func (s *connectionManagerStub) Revoke(ctx context.Context, _ string) (access.Connection, error) {
	s.captureAudit(ctx)
	s.revoked = true
	return s.connection, nil
}

func TestCompetitionMutationsCarryTransactionalAuditMetadata(t *testing.T) {
	tests := []struct {
		name, path, bearer string
		body               string
		want               competition.AuditMetadata
	}{
		{name: "team create", path: "/v1/admin/teams", bearer: "admin-secret", body: `{"id":"team-new","name":"Team New"}`, want: competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: "team-new"}},
		{name: "challenge create", path: "/v1/admin/challenges", bearer: "admin-secret", body: `{"id":"challenge-new","name":"Challenge New","revision_id":"revision-a"}`, want: competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: "challenge-new"}},
		{name: "assignment create", path: "/v1/admin/assignments", bearer: "admin-secret", body: `{"id":"assignment-new","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a"}`, want: competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: "assignment-new"}},
		{name: "connection create", path: "/v1/assignments/assignment-a/connection", bearer: "team-secret", want: competition.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.create", ResourceType: "connection"}},
		{name: "connection rotate", path: "/v1/connections/connection-a/rotate", bearer: "team-secret", want: competition.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.rotate", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "connection revoke", path: "/v1/connections/connection-a/revoke", bearer: "team-secret", want: competition.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.revoke", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "admin retry", path: "/v1/admin/connections/connection-a/retry", bearer: "admin-secret", want: competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.retry", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "admin revoke", path: "/v1/admin/connections/connection-a/revoke", bearer: "admin-secret", want: competition.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.revoke", ResourceType: "connection", ResourceID: "connection-a"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler, manager, repository, _ := competitionServerComponents(t, nil)
			request := httptest.NewRequest(http.MethodPost, test.path, bytes.NewBufferString(test.body))
			request.Header.Set("Authorization", "Bearer "+test.bearer)
			request.Header.Set("Idempotency-Key", "audit-request")
			if test.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			require.Less(t, response.Code, http.StatusBadRequest, response.Body.String())
			var got []competition.AuditMetadata
			got = append(got, repository.audits...)
			got = append(got, manager.audits...)
			require.Equal(t, []competition.AuditMetadata{test.want}, got)
		})
	}
}

func TestCreateAssignmentRegistersTetragonObservationSource(t *testing.T) {
	now := time.Now().UTC()
	repository := &competitionRepositoryStub{
		competition: competition.Competition{ID: "competition-a", Name: "Competition A", State: competition.CompetitionRunning, Version: 1, CreatedAt: now, UpdatedAt: now},
	}
	box, err := sandbox.NewSandbox("sandbox-a", "revision-a", "sysbox")
	require.NoError(t, err)
	observations := &observationRepositoryStub{}
	boxQuery := queryStub{
		get: func(context.Context, string) (sandbox.Sandbox, error) {
			return box, nil
		},
		list: func(context.Context) ([]sandbox.Sandbox, error) { return []sandbox.Sandbox{box}, nil },
	}
	registrar := &observation.Registrar{
		Sandboxes: boxQuery,
		Manifests: observationManifestStub{raw: []byte(`
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}?generation={{ generation }}"
`)},
		Competitions: repository,
		Store:        observations,
	}
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application:         applicationStub{},
		Sandboxes:           boxQuery,
		Competition:         repository,
		CompetitionState:    repository,
		Connections:         &connectionManagerStub{},
		ConnectionQueries:   repository,
		Observations:        observations,
		ObservationRegistrar: registrar,
		AdminToken:          "admin",
	})
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/assignments", bytes.NewReader([]byte(`{"id":"assignment-a","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a"}`)))
	request.Header.Set("Authorization", "Bearer admin")
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	require.Len(t, observations.items, 1)
	require.Equal(t, observation.SourceTetragon, observations.items[0].Type)
	require.Equal(t, "assignment-a", observations.items[0].AssignmentID)
	require.Equal(t, "tetragon://sandbox/sandbox-a?generation=1", observations.items[0].ExternalRef)
}

func TestListAssignmentObservationsReturnsAdminExternalRefs(t *testing.T) {
	now := time.Now().UTC()
	hash := sha256.Sum256([]byte("team-token"))
	repository := &competitionRepositoryStub{
		team:        competition.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]},
		assignment:  competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a", SandboxGeneration: 1, CreatedAt: now},
		competition: competition.Competition{ID: "competition-a", Name: "Competition A", State: competition.CompetitionRunning, Version: 1, CreatedAt: now, UpdatedAt: now},
	}
	observations := &observationRepositoryStub{items: []observation.Source{{
		ID: "observation:assignment-a:tetragon-host", CompetitionID: "competition-a", TeamID: "team-a", ChallengeID: "challenge-a",
		AssignmentID: "assignment-a", SandboxID: "sandbox-a", Generation: 1, Type: observation.SourceTetragon, Status: observation.StatusReady,
		CorrelationID: "assignment-a:tetragon-host:sandbox-a", ExternalRef: "tetragon://sandbox/sandbox-a?generation=1", UpdatedAt: now,
	}}}
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application:       applicationStub{},
		Sandboxes:         queryStub{},
		Competition:       repository,
		CompetitionState:  repository,
		Connections:       &connectionManagerStub{},
		ConnectionQueries: repository,
		Observations:      observations,
		AdminToken:        "admin",
	})
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/assignments/assignment-a/observations", nil)
	request.Header.Set("Authorization", "Bearer admin")
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.JSONEq(t, `{"observations":[{"id":"observation:assignment-a:tetragon-host","type":"tetragon","status":"ready","external_ref":"tetragon://sandbox/sandbox-a?generation=1","correlation_id":"assignment-a:tetragon-host:sandbox-a","node_id":"","window_start":"","window_end":""}]}`, recorder.Body.String())
}

func TestTeamCanReadOnlyItsConnection(t *testing.T) {
	handler, _, token := competitionServer(t)
	request := httptest.NewRequest(http.MethodGet, "/v1/connections/connection-a", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	request = httptest.NewRequest(http.MethodGet, "/v1/connections/connection-a", nil)
	request.Header.Set("Authorization", "Bearer another-team-token")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
}

func TestAdminCanRetryAndRevokeConnectionWithoutTeamToken(t *testing.T) {
	handler, manager, _ := competitionServer(t)
	for path, called := range map[string]*bool{
		"/v1/admin/connections/connection-a/retry":  &manager.retried,
		"/v1/admin/connections/connection-a/revoke": &manager.revoked,
	} {
		request := httptest.NewRequest(http.MethodPost, path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, http.StatusUnauthorized, response.Code)

		request = httptest.NewRequest(http.MethodPost, path, nil)
		request.Header.Set("Authorization", "Bearer admin-secret")
		request.Header.Set("Idempotency-Key", "admin-request")
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		require.Equal(t, http.StatusAccepted, response.Code, response.Body.String())
		require.True(t, *called)
	}
}

func TestConfiguredAdminTokenProtectsLowLevelControlPlaneEndpoints(t *testing.T) {
	handler, _, _ := competitionServer(t)
	for _, path := range []string{"/v1/sandboxes", "/v1/access-leases/lease-a"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusUnauthorized, response.Code, path)
	}
}

func TestMissingAdminTokenFailsClosed(t *testing.T) {
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
			return scenario.ScenarioRevision{}, nil
		}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }},
		Sandboxes: queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }, list: func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }},
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/sandboxes", nil))
	require.Equal(t, http.StatusUnauthorized, response.Code)
}

func competitionServer(t *testing.T) (http.Handler, *connectionManagerStub, string) {
	return competitionServerWithProfiles(t, nil)
}

func competitionServerWithProfiles(t *testing.T, profiles access.AccessProfileStore) (http.Handler, *connectionManagerStub, string) {
	handler, manager, _, token := competitionServerComponents(t, profiles)
	return handler, manager, token
}

func competitionServerComponents(t *testing.T, profiles access.AccessProfileStore) (http.Handler, *connectionManagerStub, *competitionRepositoryStub, string) {
	t.Helper()
	const token = "team-secret"
	hash := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	repository := &competitionRepositoryStub{
		team:       competition.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]},
		assignment: competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"},
		connection: access.Connection{ID: "connection-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a", CurrentLeaseID: "lease-a", State: access.ConnectionActive, ExpiresAt: now.Add(time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now},
	}
	repository.competition, _ = competition.NewCompetition("competition-a", "Competition A", now)
	_ = repository.competition.Freeze(now)
	_ = repository.competition.BeginPreparation(true, now)
	_ = repository.competition.MarkReady(4, 4, now)
	_ = repository.competition.Open(now)
	manager := &connectionManagerStub{connection: repository.connection}
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
			return scenario.ScenarioRevision{}, nil
		}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }},
		Sandboxes:   queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }, list: func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }},
		Competition: repository, CompetitionState: repository, Connections: manager, ConnectionQueries: repository, ProfileStore: profiles, AdminToken: "admin-secret",
	})
	return handler, manager, repository, token
}

var _ competition.CompetitionRepository = (*competitionRepositoryStub)(nil)

func TestRotateTeamTokenReturnsNewPlaintextOnce(t *testing.T) {
	handler, _, repository, _ := competitionServerComponents(t, nil)

	request := httptest.NewRequest(http.MethodPost, "/v1/admin/teams/team-a/rotate-token", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Equal(t, "no-store", response.Header().Get("Cache-Control"))

	var body struct {
		ID          string `json:"id"`
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "team-a", body.ID)
	require.NotEmpty(t, body.AccessToken)

	// 后端只存新 token 的 sha256 哈希，明文不落库。
	require.NotNil(t, repository.rotatedHash)
	hash := sha256.Sum256([]byte(body.AccessToken))
	require.Equal(t, hash[:], repository.rotatedHash)
}

func TestRotateTeamTokenRequiresAdmin(t *testing.T) {
	handler, _, _, _ := competitionServerComponents(t, nil)
	request := httptest.NewRequest(http.MethodPost, "/v1/admin/teams/team-a/rotate-token", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestListCompetitionAssignmentsFiltersByCompetition(t *testing.T) {
	handler, _, _, _ := competitionServerComponents(t, nil)

	request := httptest.NewRequest(http.MethodGet, "/v1/admin/competitions/competition-a/assignments", nil)
	request.Header.Set("Authorization", "Bearer admin-secret")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body struct {
		Assignments []competition.Assignment `json:"assignments"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Assignments, 1)
	require.Equal(t, "assignment-a", body.Assignments[0].ID)
}
