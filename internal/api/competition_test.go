package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/connection"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type competitionRepositoryStub struct {
	team       core.Team
	assignment core.Assignment
	connection core.Connection
	audits     []core.AuditMetadata
}

func (s *competitionRepositoryStub) CreateTeam(ctx context.Context, _ core.Team) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) GetTeamByTokenHash(_ context.Context, hash []byte) (core.Team, error) {
	if string(hash) != string(s.team.TokenHash) {
		return core.Team{}, core.ErrNotFound
	}
	return s.team, nil
}
func (s *competitionRepositoryStub) CreateChallenge(ctx context.Context, _ core.Challenge) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) CreateAssignment(ctx context.Context, assignment core.Assignment) error {
	s.captureAudit(ctx)
	s.assignment = assignment
	s.assignment.CreatedAt = time.Now().UTC()
	return nil
}
func (s *competitionRepositoryStub) GetAssignment(_ context.Context, id string) (core.Assignment, error) {
	if id != s.assignment.ID {
		return core.Assignment{}, core.ErrNotFound
	}
	return s.assignment, nil
}
func (s *competitionRepositoryStub) ListAssignments(context.Context) ([]core.Assignment, error) {
	return []core.Assignment{s.assignment}, nil
}
func (s *competitionRepositoryStub) CreateConnection(ctx context.Context, _ core.Connection) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) GetConnection(_ context.Context, id string) (core.Connection, error) {
	if id != s.connection.ID {
		return core.Connection{}, core.ErrNotFound
	}
	return s.connection, nil
}
func (s *competitionRepositoryStub) GetConnectionByAssignment(_ context.Context, id string) (core.Connection, error) {
	if id != s.assignment.ID {
		return core.Connection{}, core.ErrNotFound
	}
	return s.connection, nil
}
func (s *competitionRepositoryStub) UpdateConnection(ctx context.Context, _ core.Connection, _ int64) error {
	s.captureAudit(ctx)
	return nil
}
func (s *competitionRepositoryStub) ListConnections(context.Context) ([]core.Connection, error) {
	return []core.Connection{s.connection}, nil
}
func (*competitionRepositoryStub) AppendAuditEvent(context.Context, string, string, string, string, string) error {
	return nil
}

func (s *competitionRepositoryStub) captureAudit(ctx context.Context) {
	if metadata, ok := core.AuditMetadataFromContext(ctx); ok {
		s.audits = append(s.audits, metadata)
	}
}

type connectionManagerStub struct {
	connection core.Connection
	retried    bool
	revoked    bool
	audits     []core.AuditMetadata
	createKey  string
	rotateKey  string
	retryKey   string
}

func (s *connectionManagerStub) Create(ctx context.Context, _, key string) (connection.Result, error) {
	s.captureAudit(ctx)
	s.createKey = key
	return connection.Result{Connection: s.connection, Token: "profile-token"}, nil
}
func (s *connectionManagerStub) Rotate(ctx context.Context, _, key string) (connection.Result, error) {
	s.captureAudit(ctx)
	s.rotateKey = key
	return connection.Result{Connection: s.connection, Token: "rotated-profile-token"}, nil
}

func (s *connectionManagerStub) captureAudit(ctx context.Context) {
	if metadata, ok := core.AuditMetadataFromContext(ctx); ok {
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
		return "", core.ErrNotFound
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
func (s *connectionManagerStub) Retry(ctx context.Context, _, key string) (connection.Result, error) {
	s.captureAudit(ctx)
	s.retried = true
	s.retryKey = key
	return connection.Result{Connection: s.connection, Token: "replacement-token"}, nil
}
func (s *connectionManagerStub) Revoke(ctx context.Context, _ string) (core.Connection, error) {
	s.captureAudit(ctx)
	s.revoked = true
	return s.connection, nil
}

func TestCompetitionMutationsCarryTransactionalAuditMetadata(t *testing.T) {
	tests := []struct {
		name, path, bearer string
		body               string
		want               core.AuditMetadata
	}{
		{name: "team create", path: "/v1/admin/teams", bearer: "admin-secret", body: `{"id":"team-new","name":"Team New"}`, want: core.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: "team-new"}},
		{name: "challenge create", path: "/v1/admin/challenges", bearer: "admin-secret", body: `{"id":"challenge-new","name":"Challenge New","revision_id":"revision-a"}`, want: core.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: "challenge-new"}},
		{name: "assignment create", path: "/v1/admin/assignments", bearer: "admin-secret", body: `{"id":"assignment-new","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a"}`, want: core.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: "assignment-new"}},
		{name: "connection create", path: "/v1/assignments/assignment-a/connection", bearer: "team-secret", want: core.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.create", ResourceType: "connection"}},
		{name: "connection rotate", path: "/v1/connections/connection-a/rotate", bearer: "team-secret", want: core.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.rotate", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "connection revoke", path: "/v1/connections/connection-a/revoke", bearer: "team-secret", want: core.AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.revoke", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "admin retry", path: "/v1/admin/connections/connection-a/retry", bearer: "admin-secret", want: core.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.retry", ResourceType: "connection", ResourceID: "connection-a"}},
		{name: "admin revoke", path: "/v1/admin/connections/connection-a/revoke", bearer: "admin-secret", want: core.AuditMetadata{ActorType: "admin", ActorID: "admin", Action: "connection.revoke", ResourceType: "connection", ResourceID: "connection-a"}},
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
			var got []core.AuditMetadata
			got = append(got, repository.audits...)
			got = append(got, manager.audits...)
			require.Equal(t, []core.AuditMetadata{test.want}, got)
		})
	}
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
	handler := api.NewServer(api.Dependencies{
		Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (core.ScenarioRevision, error) {
			return core.ScenarioRevision{}, nil
		}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }},
		Sandboxes: queryStub{get: func(context.Context, string) (core.Sandbox, error) { return core.Sandbox{}, core.ErrNotFound }, list: func(context.Context) ([]core.Sandbox, error) { return nil, nil }},
	})
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/sandboxes", nil))
	require.Equal(t, http.StatusUnauthorized, response.Code)
}

func competitionServer(t *testing.T) (http.Handler, *connectionManagerStub, string) {
	return competitionServerWithProfiles(t, nil)
}

func competitionServerWithProfiles(t *testing.T, profiles core.AccessProfileStore) (http.Handler, *connectionManagerStub, string) {
	handler, manager, _, token := competitionServerComponents(t, profiles)
	return handler, manager, token
}

func competitionServerComponents(t *testing.T, profiles core.AccessProfileStore) (http.Handler, *connectionManagerStub, *competitionRepositoryStub, string) {
	t.Helper()
	const token = "team-secret"
	hash := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	repository := &competitionRepositoryStub{
		team:       core.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]},
		assignment: core.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"},
		connection: core.Connection{ID: "connection-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a", CurrentLeaseID: "lease-a", State: core.ConnectionActive, ExpiresAt: now.Add(time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now},
	}
	manager := &connectionManagerStub{connection: repository.connection}
	handler := api.NewServer(api.Dependencies{
		Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (core.ScenarioRevision, error) {
			return core.ScenarioRevision{}, nil
		}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }},
		Sandboxes:   queryStub{get: func(context.Context, string) (core.Sandbox, error) { return core.Sandbox{}, core.ErrNotFound }, list: func(context.Context) ([]core.Sandbox, error) { return nil, nil }},
		Competition: repository, Connections: manager, ProfileStore: profiles, AdminToken: "admin-secret",
	})
	return handler, manager, repository, token
}

var _ core.CompetitionRepository = (*competitionRepositoryStub)(nil)
