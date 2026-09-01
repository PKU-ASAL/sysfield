package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

type healthProbeStub struct{ err error }

func (s healthProbeStub) Health(context.Context) error { return s.err }

func TestHealthReportsDependencyFailure(t *testing.T) {
	server := httpapi.NewServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, Health: healthProbeStub{err: errors.New("database unavailable")}})
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.JSONEq(t, `{"status":"unavailable","component":"database"}`, recorder.Body.String())
}

type applicationStub struct {
	publish func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error)
	prepare func(context.Context, string, int) ([]string, error)
}

type rawBundleApplicationStub struct {
	applicationStub
	publishRaw func(context.Context, string, []byte) (scenario.ScenarioRevision, error)
	resolveRaw func(context.Context, string, []byte) (scenario.ScenarioResolution, error)
}

func (s rawBundleApplicationStub) PublishRawScenarioBundle(ctx context.Context, id string, raw []byte) (scenario.ScenarioRevision, error) {
	return s.publishRaw(ctx, id, raw)
}
func (s rawBundleApplicationStub) ResolveRawScenarioBundle(ctx context.Context, id string, raw []byte) (scenario.ScenarioResolution, error) {
	return s.resolveRaw(ctx, id, raw)
}

func TestRawBundleResolveEndpointReturnsRevisionExistence(t *testing.T) {
	digest := strings.Repeat("a", 64)
	revision, err := scenario.NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", []byte("topology"), scenario.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: 3, ManifestVersion: 1})
	require.NoError(t, err)
	app := rawBundleApplicationStub{applicationStub: applicationStub{}, resolveRaw: func(_ context.Context, id string, raw []byte) (scenario.ScenarioResolution, error) {
		require.Equal(t, "campus", id)
		require.Equal(t, []byte("raw"), raw)
		return scenario.ScenarioResolution{Revision: revision, Exists: true}, nil
	}}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPut, "/v1/scenarios/campus/revisions/bundle/resolve", strings.NewReader("raw"))
	request.Header.Set("Content-Type", "application/gzip")
	app.publish = func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
		return scenario.ScenarioRevision{}, nil
	}
	app.prepare = func(context.Context, string, int) ([]string, error) { return nil, nil }
	newAdminServer(httpapi.Dependencies{Application: app, Sandboxes: queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }, list: func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }}}).ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	// created_at 是真实时间戳，剔除后再比对其余字段。
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.NotEmpty(t, body["created_at"], "响应应暴露 created_at")
	delete(body, "created_at")
	remaining, err := json.Marshal(body)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"`+revision.ID+`","scenario_id":"campus","provider":"sysbox","source":"topology.hcl","digest":"`+revision.Digest+`","bundle":{"Digest":"`+digest+`","Ref":"sha256:`+digest+`","Size":3,"ManifestVersion":1},"competition_eligible":true,"exists":true}`, string(remaining))
}
func TestRawBundleEndpointPassesOnlyPathIdentityAndBytes(t *testing.T) {
	app := rawBundleApplicationStub{applicationStub: applicationStub{}, publishRaw: func(_ context.Context, id string, raw []byte) (scenario.ScenarioRevision, error) {
		require.Equal(t, "campus", id)
		require.Equal(t, []byte("raw"), raw)
		digest := strings.Repeat("b", 64)
		return scenario.NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", []byte("topology"), scenario.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: 3, ManifestVersion: 1})
	}}
	app.publish = func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
		return scenario.ScenarioRevision{}, nil
	}
	app.prepare = func(context.Context, string, int) ([]string, error) { return nil, nil }
	handler := newAdminServer(httpapi.Dependencies{Application: app, Sandboxes: queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }, list: func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }}})
	request := httptest.NewRequest(http.MethodPut, "/v1/scenarios/campus/revisions/bundle", strings.NewReader("raw"))
	request.Header.Set("Content-Type", "application/gzip")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, true, body["competition_eligible"])
}

func (s applicationStub) PublishScenario(ctx context.Context, scenarioID, provider, source string, content []byte) (scenario.ScenarioRevision, error) {
	return s.publish(ctx, scenarioID, provider, source, content)
}

func (s applicationStub) PrepareScenario(ctx context.Context, revisionID string, count int) ([]string, error) {
	return s.prepare(ctx, revisionID, count)
}

func (s applicationStub) ListScenarios(context.Context) ([]scenario.ScenarioRevision, error) {
	return nil, nil
}

type queryStub struct {
	get  func(context.Context, string) (sandbox.Sandbox, error)
	list func(context.Context) ([]sandbox.Sandbox, error)
}

type initializationQueryStub struct {
	queryStub
	getInitialization   func(context.Context, string, int64) (initialization.Initialization, error)
	listGeneratedValues func(context.Context, string, int64) ([]initialization.GeneratedValueMetadata, error)
}

func (s initializationQueryStub) GetInitialization(ctx context.Context, sandbox string, generation int64) (initialization.Initialization, error) {
	return s.getInitialization(ctx, sandbox, generation)
}

func (s initializationQueryStub) ListGeneratedValueMetadata(ctx context.Context, sandbox string, generation int64) ([]initialization.GeneratedValueMetadata, error) {
	return s.listGeneratedValues(ctx, sandbox, generation)
}

func (s queryStub) GetSandbox(ctx context.Context, id string) (sandbox.Sandbox, error) {
	return s.get(ctx, id)
}

func (s queryStub) ListSandboxes(ctx context.Context) ([]sandbox.Sandbox, error) {
	return s.list(ctx)
}

func newServer(app applicationStub, queries queryStub) http.Handler {
	if app.publish == nil {
		app.publish = func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
			return scenario.ScenarioRevision{}, nil
		}
	}
	if app.prepare == nil {
		app.prepare = func(context.Context, string, int) ([]string, error) { return nil, nil }
	}
	if queries.get == nil {
		queries.get = func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }
	}
	if queries.list == nil {
		queries.list = func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }
	}
	return newAdminServer(httpapi.Dependencies{Application: app, Sandboxes: queries})
}

func newAdminServer(deps httpapi.Dependencies) http.Handler {
	deps.AdminToken = "test-admin-token"
	next := httpapi.NewServer(deps)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer test-admin-token")
		next.ServeHTTP(w, r)
	})
}

func TestHealth(t *testing.T) {
	recorder := httptest.NewRecorder()
	newServer(applicationStub{}, queryStub{}).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/health", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, "application/json", recorder.Header().Get("Content-Type"))
	require.JSONEq(t, `{"status":"ok"}`, recorder.Body.String())
}

func TestPublishScenarioUsesApplicationAndRequestContext(t *testing.T) {
	type contextKey string
	const key contextKey = "request"
	app := applicationStub{publish: func(ctx context.Context, scenarioID, provider, source string, content []byte) (scenario.ScenarioRevision, error) {
		require.Equal(t, "present", ctx.Value(key))
		require.Equal(t, "test-small", scenarioID)
		require.Equal(t, "sysbox", provider)
		require.Equal(t, "topology.hcl", source)
		require.Equal(t, []byte("resource {}"), content)
		return scenario.NewScenarioRevision(scenarioID, provider, source, content)
	}}
	req := httptest.NewRequest(http.MethodPost, "/v1/scenarios/test-small/revisions", strings.NewReader(`{"provider":"sysbox","source":"topology.hcl","content":"resource {}"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), key, "present"))
	recorder := httptest.NewRecorder()
	newServer(app, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusCreated, recorder.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, "test-small", body["scenario_id"])
	require.Equal(t, "sysbox", body["provider"])
	require.NotEmpty(t, body["id"])
	require.NotEmpty(t, body["digest"])
	require.Equal(t, false, body["competition_eligible"])
}

func TestPrepareScenarioReturnsAccepted(t *testing.T) {
	app := applicationStub{prepare: func(_ context.Context, revision string, count int) ([]string, error) {
		require.Equal(t, "test-small-abc", revision)
		require.Equal(t, 2, count)
		return []string{"test-small-abc-001", "test-small-abc-002"}, nil
	}}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/test-small-abc/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	newServer(app, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusAccepted, recorder.Code)
	require.JSONEq(t, `{"sandbox_ids":["test-small-abc-001","test-small-abc-002"]}`, recorder.Body.String())
}

func TestPrepareScenarioRejectsInstanceCountAboveCIDRCapacity(t *testing.T) {
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", strings.NewReader(`{"instances":255}`))
	req.Header.Set("Content-Type", "application/json")
	newServer(applicationStub{}, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "between 1 and 254")
}

func TestListAndGetSandboxes(t *testing.T) {
	a, err := sandbox.NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, err)
	b, err := sandbox.NewSandbox("box-b", "rev-a", "sysbox")
	require.NoError(t, err)
	queries := queryStub{
		list: func(context.Context) ([]sandbox.Sandbox, error) { return []sandbox.Sandbox{a, b}, nil },
		get: func(_ context.Context, id string) (sandbox.Sandbox, error) {
			require.Equal(t, "box-a", id)
			return a, nil
		},
	}
	recorder := httptest.NewRecorder()
	newServer(applicationStub{}, queries).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"sandboxes":[{"id":"box-a","revision_id":"rev-a","provider":"sysbox","generation":1,"state":"pending","version":0},{"id":"box-b","revision_id":"rev-a","provider":"sysbox","generation":1,"state":"pending","version":0}]}`, recorder.Body.String())

	recorder = httptest.NewRecorder()
	newServer(applicationStub{}, queries).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes/box-a", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"id":"box-a","revision_id":"rev-a","provider":"sysbox","generation":1,"state":"pending","version":0}`, recorder.Body.String())
}

func TestGetSandboxExposesSafeInitializationProjection(t *testing.T) {
	box, err := sandbox.NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, err)
	now := time.Date(2026, time.August, 14, 8, 0, 0, 0, time.UTC)
	queries := initializationQueryStub{
		queryStub: queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return box, nil }},
		getInitialization: func(_ context.Context, sandbox string, generation int64) (initialization.Initialization, error) {
			require.Equal(t, box.ID(), sandbox)
			require.Equal(t, box.Generation(), generation)
			return initialization.Initialization{SandboxID: sandbox, Generation: generation, State: initialization.InitializationVerifying, Attempt: 2, BundleDigest: strings.Repeat("a", 64)}, nil
		},
		listGeneratedValues: func(_ context.Context, sandbox string, generation int64) ([]initialization.GeneratedValueMetadata, error) {
			return []initialization.GeneratedValueMetadata{{ID: "value-a", SandboxID: sandbox, Generation: generation, DefinitionKey: "proof", Purpose: "canary", Digest: strings.Repeat("b", 64), DefinitionDigest: strings.Repeat("c", 64), State: initialization.GeneratedValueActive, CreatedAt: now}}, nil
		},
	}
	handler := newAdminServer(httpapi.Dependencies{Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
		return scenario.ScenarioRevision{}, nil
	}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }}, Sandboxes: queries})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes/box-a", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"id":"box-a","revision_id":"rev-a","provider":"sysbox","generation":1,"state":"pending","version":0,"initialization":{"state":"verifying","generation":1,"attempt":2,"bundle_digest":"`+strings.Repeat("a", 64)+`","last_error_class":"","generated_values":[{"id":"value-a","definition_key":"proof","purpose":"canary","digest":"`+strings.Repeat("b", 64)+`","definition_digest":"`+strings.Repeat("c", 64)+`","state":"active","created_at":"2026-08-14T08:00:00Z"}]}}`, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "secret_ref")
	require.NotContains(t, recorder.Body.String(), "plaintext")
}

func TestGetSandboxOmitsInitializationForLegacySnapshot(t *testing.T) {
	box, err := sandbox.NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, err)
	queries := initializationQueryStub{
		queryStub: queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return box, nil }},
		getInitialization: func(context.Context, string, int64) (initialization.Initialization, error) {
			return initialization.Initialization{}, sandbox.ErrNotFound
		},
		listGeneratedValues: func(context.Context, string, int64) ([]initialization.GeneratedValueMetadata, error) {
			t.Fatal("values must not be queried without initialization")
			return nil, nil
		},
	}
	handler := newAdminServer(httpapi.Dependencies{Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
		return scenario.ScenarioRevision{}, nil
	}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }}, Sandboxes: queries})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes/box-a", nil))
	require.Equal(t, http.StatusOK, recorder.Code)
	require.NotContains(t, recorder.Body.String(), "initialization")
}

func TestStableErrorMappings(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", sandbox.ErrNotFound, http.StatusNotFound, "not_found"},
		{"conflict", sandbox.ErrConflict, http.StatusConflict, "conflict"},
		{"already exists", sandbox.ErrAlreadyExists, http.StatusConflict, "conflict"},
		{"invalid", httpapi.NewRequestValidationError("invalid request", nil), http.StatusBadRequest, "invalid_request"},
		{"competition not ready", competition.ErrCompetitionNotReady, http.StatusConflict, "competition_not_ready"},
		{"competition transition", competition.ErrCompetitionTransition, http.StatusConflict, "competition_transition"},
		{"preflight not passed", competition.ErrCompetitionNotPreflight, http.StatusConflict, "preflight_not_passed"},
		{"competition still running", competition.ErrCompetitionStillRunning, http.StatusConflict, "competition_still_running"},
		{"preparation not running", competition.ErrPreparationNotRunning, http.StatusConflict, "preparation_not_running"},
		{"preparation item failed", competition.ErrPreparationItemFailed, http.StatusConflict, "preparation_item_failed"},
		{"duplicate matrix item", competition.ErrDuplicateMatrixItem, http.StatusConflict, "duplicate_matrix_item"},
		{"invalid competition resource", competition.ErrInvalidCompetitionResource, http.StatusConflict, "invalid_competition_resource"},
		{"invalid competition", competition.ErrInvalidCompetition, http.StatusBadRequest, "invalid_competition"},
		{"invalid preparation", competition.ErrInvalidPreparation, http.StatusBadRequest, "invalid_preparation"},
		{"invalid preparation item", competition.ErrInvalidPreparationItem, http.StatusBadRequest, "invalid_preparation_item"},
		{"preparation item not found", competition.ErrPreparationItemNotFound, http.StatusNotFound, "not_found"},
		{"internal", errors.New("database unavailable"), http.StatusInternalServerError, "internal_error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := applicationStub{prepare: func(context.Context, string, int) ([]string, error) { return nil, test.err }}
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", strings.NewReader(`{"instances":2}`))
			req.Header.Set("Content-Type", "application/json")
			newServer(app, queryStub{}).ServeHTTP(recorder, req)
			require.Equal(t, test.status, recorder.Code)
			var body struct {
				Code, Message string
				Details       any
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
			require.Equal(t, test.code, body.Code)
			require.NotEmpty(t, body.Message)
			if test.status == http.StatusInternalServerError {
				require.NotContains(t, recorder.Body.String(), "database unavailable")
			}
		})
	}
}

// A mapped domain error must name its own failure class instead of the opaque
// "internal server error"; the operator otherwise cannot tell a wrong-state
// button click from a crash. Only the sentinel's own text is emitted, so no
// wrapped context can leak into the response body.
func TestMappedDomainErrorCarriesItsOwnReason(t *testing.T) {
	wrapped := fmt.Errorf("begin preparation for %q: %w", "comp-a", competition.ErrInvalidPreparation)
	app := applicationStub{prepare: func(context.Context, string, int) ([]string, error) { return nil, wrapped }}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	newServer(app, queryStub{}).ServeHTTP(recorder, req)

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.JSONEq(t, `{"code":"invalid_preparation","message":"invalid preparation","details":null}`, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "comp-a")
}

func TestInvalidStoredSandboxIsSanitizedInternalError(t *testing.T) {
	queries := queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) {
		return sandbox.Sandbox{}, errors.Join(sandbox.ErrInvalidSandbox, errors.New("corrupt provider payload secret"))
	}}
	recorder := httptest.NewRecorder()
	newServer(applicationStub{}, queries).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes/box-a", nil))
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.JSONEq(t, `{"code":"internal_error","message":"internal server error","details":null}`, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "secret")
}

func TestWorkflowClientValidationMapsToBadRequest(t *testing.T) {
	app := applicationStub{prepare: func(context.Context, string, int) ([]string, error) {
		return nil, httpapi.NewRequestValidationError("instances are invalid", map[string]string{"instances": "out of range"})
	}}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	newServer(app, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
	require.Contains(t, recorder.Body.String(), "instances are invalid")
}

func TestPostRequiresJSONContentType(t *testing.T) {
	tests := []struct {
		name, contentType string
		want              int
	}{
		{"missing", "", http.StatusUnsupportedMediaType},
		{"plain text", "text/plain", http.StatusUnsupportedMediaType},
		{"json", "application/json", http.StatusAccepted},
		{"json charset", "application/json; charset=utf-8", http.StatusAccepted},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", strings.NewReader(`{"instances":2}`))
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			newServer(applicationStub{}, queryStub{}).ServeHTTP(recorder, req)
			require.Equal(t, test.want, recorder.Code)
			if test.want == http.StatusUnsupportedMediaType {
				require.JSONEq(t, `{"code":"unsupported_media_type","message":"Content-Type must be application/json","details":null}`, recorder.Body.String())
			}
		})
	}
}

func TestJSONRequestsAreStrictAndLimited(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
	}{
		{"unknown field", `{"instances":2,"extra":true}`, http.StatusBadRequest},
		{"multiple values", `{"instances":2}{"instances":2}`, http.StatusBadRequest},
		{"missing field", `{}`, http.StatusBadRequest},
		{"too large", `{"instances":2,"padding":"` + strings.Repeat("x", 2<<20) + `"}`, http.StatusRequestEntityTooLarge},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/rev-a/prepare", bytes.NewBufferString(test.body))
			req.Header.Set("Content-Type", "application/json")
			newServer(applicationStub{}, queryStub{}).ServeHTTP(recorder, req)
			require.Equal(t, test.status, recorder.Code)
			require.Contains(t, recorder.Header().Get("Content-Type"), "application/json")
		})
	}
}
