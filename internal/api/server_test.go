package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/api"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type applicationStub struct {
	publish func(context.Context, string, string, string, []byte) (core.ScenarioRevision, error)
	prepare func(context.Context, string, int) ([]string, error)
}

type bundleApplicationStub struct {
	applicationStub
	publishBundle func(context.Context, string, string, string, []byte, core.BundleDescriptor) (core.ScenarioRevision, error)
}

func (s bundleApplicationStub) PublishScenarioBundle(ctx context.Context, id, provider, source string, raw []byte, d core.BundleDescriptor) (core.ScenarioRevision, error) {
	return s.publishBundle(ctx, id, provider, source, raw, d)
}

func TestPublishScenarioBundleUsesBundleCapability(t *testing.T) {
	called := false
	app := bundleApplicationStub{applicationStub: applicationStub{publish: func(context.Context, string, string, string, []byte) (core.ScenarioRevision, error) {
		t.Fatal("legacy publish called")
		return core.ScenarioRevision{}, nil
	}}, publishBundle: func(_ context.Context, id, provider, source string, raw []byte, d core.BundleDescriptor) (core.ScenarioRevision, error) {
		called = true
		require.Equal(t, []byte("bundle"), raw)
		return core.NewScenarioRevisionWithBundle(id, provider, source, []byte("topology"), d)
	}}
	handler := api.NewServer(api.Dependencies{Application: app, Sandboxes: queryStub{}})
	body := `{"provider":"sysbox","source":"topology.hcl","bundle":"YnVuZGxl","bundle_digest":"` + strings.Repeat("a", 64) + `","bundle_size":6,"manifest_version":1}`
	request := httptest.NewRequest(http.MethodPost, "/v1/scenarios/campus/revisions", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	require.True(t, called)
}

func (s applicationStub) PublishScenario(ctx context.Context, scenarioID, provider, source string, content []byte) (core.ScenarioRevision, error) {
	return s.publish(ctx, scenarioID, provider, source, content)
}

func (s applicationStub) PrepareScenario(ctx context.Context, revisionID string, count int) ([]string, error) {
	return s.prepare(ctx, revisionID, count)
}

type queryStub struct {
	get  func(context.Context, string) (core.Sandbox, error)
	list func(context.Context) ([]core.Sandbox, error)
}

func (s queryStub) GetSandbox(ctx context.Context, id string) (core.Sandbox, error) {
	return s.get(ctx, id)
}

func (s queryStub) ListSandboxes(ctx context.Context) ([]core.Sandbox, error) {
	return s.list(ctx)
}

func newServer(app applicationStub, queries queryStub) http.Handler {
	if app.publish == nil {
		app.publish = func(context.Context, string, string, string, []byte) (core.ScenarioRevision, error) {
			return core.ScenarioRevision{}, nil
		}
	}
	if app.prepare == nil {
		app.prepare = func(context.Context, string, int) ([]string, error) { return nil, nil }
	}
	if queries.get == nil {
		queries.get = func(context.Context, string) (core.Sandbox, error) { return core.Sandbox{}, core.ErrNotFound }
	}
	if queries.list == nil {
		queries.list = func(context.Context) ([]core.Sandbox, error) { return nil, nil }
	}
	return api.NewServer(api.Dependencies{Application: app, Sandboxes: queries})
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
	app := applicationStub{publish: func(ctx context.Context, scenarioID, provider, source string, content []byte) (core.ScenarioRevision, error) {
		require.Equal(t, "present", ctx.Value(key))
		require.Equal(t, "campus-easy", scenarioID)
		require.Equal(t, "sysbox", provider)
		require.Equal(t, "topology.hcl", source)
		require.Equal(t, []byte("resource {}"), content)
		return core.NewScenarioRevision(scenarioID, provider, source, content)
	}}
	req := httptest.NewRequest(http.MethodPost, "/v1/scenarios/campus-easy/revisions", strings.NewReader(`{"provider":"sysbox","source":"topology.hcl","content":"resource {}"}`))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(context.WithValue(req.Context(), key, "present"))
	recorder := httptest.NewRecorder()
	newServer(app, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusCreated, recorder.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &body))
	require.Equal(t, "campus-easy", body["scenario_id"])
	require.Equal(t, "sysbox", body["provider"])
	require.NotEmpty(t, body["id"])
	require.NotEmpty(t, body["digest"])
}

func TestPrepareScenarioReturnsAccepted(t *testing.T) {
	app := applicationStub{prepare: func(_ context.Context, revision string, count int) ([]string, error) {
		require.Equal(t, "campus-easy-abc", revision)
		require.Equal(t, 2, count)
		return []string{"campus-easy-abc-001", "campus-easy-abc-002"}, nil
	}}
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/scenario-revisions/campus-easy-abc/prepare", strings.NewReader(`{"instances":2}`))
	req.Header.Set("Content-Type", "application/json")
	newServer(app, queryStub{}).ServeHTTP(recorder, req)
	require.Equal(t, http.StatusAccepted, recorder.Code)
	require.JSONEq(t, `{"sandbox_ids":["campus-easy-abc-001","campus-easy-abc-002"]}`, recorder.Body.String())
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
	a, err := core.NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, err)
	b, err := core.NewSandbox("box-b", "rev-a", "sysbox")
	require.NoError(t, err)
	queries := queryStub{
		list: func(context.Context) ([]core.Sandbox, error) { return []core.Sandbox{a, b}, nil },
		get:  func(_ context.Context, id string) (core.Sandbox, error) { require.Equal(t, "box-a", id); return a, nil },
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

func TestStableErrorMappings(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"not found", core.ErrNotFound, http.StatusNotFound, "not_found"},
		{"conflict", core.ErrConflict, http.StatusConflict, "conflict"},
		{"already exists", core.ErrAlreadyExists, http.StatusConflict, "conflict"},
		{"invalid", api.NewRequestValidationError("invalid request", nil), http.StatusBadRequest, "invalid_request"},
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

func TestInvalidStoredSandboxIsSanitizedInternalError(t *testing.T) {
	queries := queryStub{get: func(context.Context, string) (core.Sandbox, error) {
		return core.Sandbox{}, errors.Join(core.ErrInvalidSandbox, errors.New("corrupt provider payload secret"))
	}}
	recorder := httptest.NewRecorder()
	newServer(applicationStub{}, queries).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/sandboxes/box-a", nil))
	require.Equal(t, http.StatusInternalServerError, recorder.Code)
	require.JSONEq(t, `{"code":"internal_error","message":"internal server error","details":null}`, recorder.Body.String())
	require.NotContains(t, recorder.Body.String(), "secret")
}

func TestWorkflowClientValidationMapsToBadRequest(t *testing.T) {
	app := applicationStub{prepare: func(context.Context, string, int) ([]string, error) {
		return nil, api.NewRequestValidationError("instances are invalid", map[string]string{"instances": "out of range"})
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
