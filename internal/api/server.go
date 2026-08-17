package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/connection"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
)

const maxRequestBody = 2 << 20
const profileTokenHeader = "X-CyberField-Profile-Token"
const idempotencyKeyHeader = "Idempotency-Key"

type Application interface {
	PublishScenario(context.Context, string, string, string, []byte) (core.ScenarioRevision, error)
	PrepareScenario(context.Context, string, int) ([]string, error)
}

type SandboxQueries interface {
	GetSandbox(context.Context, string) (core.Sandbox, error)
	ListSandboxes(context.Context) ([]core.Sandbox, error)
}

type initializationProjectionQueries interface {
	GetInitialization(context.Context, string, int64) (core.Initialization, error)
	ListGeneratedValueMetadata(context.Context, string, int64) ([]core.GeneratedValueMetadata, error)
}

type Dependencies struct {
	Application  Application
	Sandboxes    SandboxQueries
	Destroyer    core.SandboxDestroyRequestStore
	Ingress      *ingress.Service
	ProfileStore core.AccessProfileStore
	Competition  core.CompetitionRepository
	Connections  connectionManager
	AdminToken   string
	Health       interface {
		Health(context.Context) error
	}
	Metrics interface {
		PrometheusMetrics(context.Context) (string, error)
	}
}

type connectionManager interface {
	Create(context.Context, string, string) (connection.Result, error)
	Rotate(context.Context, string, string) (connection.Result, error)
	Retry(context.Context, string, string) (connection.Result, error)
	Revoke(context.Context, string) (core.Connection, error)
}

type server struct {
	application  Application
	sandboxes    SandboxQueries
	destroyer    core.SandboxDestroyRequestStore
	ingress      *ingress.Service
	profileStore core.AccessProfileStore
	competition  core.CompetitionRepository
	connections  connectionManager
	adminToken   string
	healthProbe  interface {
		Health(context.Context) error
	}
	metrics interface {
		PrometheusMetrics(context.Context) (string, error)
	}
}

type RequestValidationError struct {
	message string
	details any
}

func NewRequestValidationError(message string, details any) error {
	return &RequestValidationError{message: message, details: details}
}

func (e *RequestValidationError) Error() string { return e.message }

func NewServer(deps Dependencies) http.Handler {
	if deps.Application == nil || deps.Sandboxes == nil {
		panic("api dependencies must not be nil")
	}
	s := &server{application: deps.Application, sandboxes: deps.Sandboxes, destroyer: deps.Destroyer, ingress: deps.Ingress, profileStore: deps.ProfileStore, competition: deps.Competition, connections: deps.Connections, adminToken: deps.AdminToken, healthProbe: deps.Health, metrics: deps.Metrics}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("GET /metrics", s.serveMetrics)
	mux.HandleFunc("POST /v1/scenarios/{scenario}/revisions", s.adminOnly(s.publishScenario))
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle", s.adminOnly(s.publishScenarioBundle))
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle/resolve", s.adminOnly(s.resolveScenarioBundle))
	mux.HandleFunc("POST /v1/scenario-revisions/{revision}/prepare", s.adminOnly(s.prepareScenario))
	mux.HandleFunc("GET /v1/sandboxes", s.adminOnly(s.listSandboxes))
	mux.HandleFunc("GET /v1/sandboxes/{sandbox}", s.adminOnly(s.getSandbox))
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/destroy", s.adminOnly(s.destroySandbox))
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/destroy/retry", s.adminOnly(s.retryDestroySandbox))
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/access-leases", s.adminOnly(s.createAccessLease))
	mux.HandleFunc("GET /v1/access-leases/{lease}", s.adminOnly(s.getAccessLease))
	mux.HandleFunc("POST /v1/access-leases/{lease}/revoke", s.adminOnly(s.revokeAccessLease))
	mux.HandleFunc("POST /v1/access-leases/{lease}/profile", s.adminOnly(s.downloadAccessProfile))
	mux.HandleFunc("GET /v1/access-leases/{lease}/profile/{token}", s.adminOnly(s.downloadAccessProfile))
	if s.competition != nil && s.connections != nil {
		mux.HandleFunc("POST /v1/admin/teams", s.createTeam)
		mux.HandleFunc("POST /v1/admin/challenges", s.createChallenge)
		mux.HandleFunc("POST /v1/admin/assignments", s.createAssignment)
		mux.HandleFunc("GET /v1/admin/assignments", s.listAssignments)
		mux.HandleFunc("GET /v1/admin/connections", s.listConnections)
		mux.HandleFunc("POST /v1/admin/connections/{connection}/retry", s.retryConnectionAsAdmin)
		mux.HandleFunc("POST /v1/admin/connections/{connection}/revoke", s.revokeConnectionAsAdmin)
		mux.HandleFunc("POST /v1/assignments/{assignment}/connection", s.createConnection)
		mux.HandleFunc("GET /v1/connections/{connection}", s.getConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/rotate", s.rotateConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/revoke", s.revokeConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/profile", s.downloadConnectionProfile)
		mux.HandleFunc("GET /v1/connections/{connection}/profile/{token}", s.downloadConnectionProfile)
	}
	return mux
}

func (s *server) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.requireAdmin(w, r) {
			next(w, r)
		}
	}
}

func (s *server) health(w http.ResponseWriter, r *http.Request) {
	if s.healthProbe != nil {
		if err := s.healthProbe.Health(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable", "component": "database"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
func (s *server) serveMetrics(w http.ResponseWriter, r *http.Request) {
	if s.metrics == nil {
		writeJSON(w, http.StatusServiceUnavailable, errorEnvelope{Code: "metrics_unavailable", Message: "metrics unavailable"})
		return
	}
	body, err := s.metrics.PrometheusMetrics(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

type errorEnvelope struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details"`
}

func writeError(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, errorEnvelope{Code: "internal_error", Message: "internal server error", Details: nil}
	switch {
	case errors.Is(err, core.ErrNotFound):
		status, body = http.StatusNotFound, errorEnvelope{Code: "not_found", Message: "resource not found", Details: nil}
	case errors.Is(err, core.ErrAlreadyExists), errors.Is(err, core.ErrConflict):
		status, body = http.StatusConflict, errorEnvelope{Code: "conflict", Message: "resource conflict", Details: nil}
	default:
		var validation *RequestValidationError
		if errors.As(err, &validation) {
			status, body = http.StatusBadRequest, errorEnvelope{Code: "invalid_request", Message: validation.message, Details: validation.details}
		}
	}
	writeJSON(w, status, body)
}

func writeInvalid(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusBadRequest, errorEnvelope{Code: "invalid_request", Message: message, Details: nil})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeSecretJSON(w http.ResponseWriter, status int, value any) {
	setSecretResponseHeaders(w)
	writeJSON(w, status, value)
}

func setSecretResponseHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func profileToken(r *http.Request) string {
	if token := strings.TrimSpace(r.Header.Get(profileTokenHeader)); token != "" {
		return token
	}
	return r.PathValue("token")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errUnsupportedMediaType
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return tooLarge
		}
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain one JSON object")
	}
	return nil
}

var errUnsupportedMediaType = errors.New("unsupported media type")

func decodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, errUnsupportedMediaType) {
		writeJSON(w, http.StatusUnsupportedMediaType, errorEnvelope{Code: "unsupported_media_type", Message: "Content-Type must be application/json", Details: nil})
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorEnvelope{Code: "request_too_large", Message: "request body exceeds 2 MiB", Details: nil})
		return
	}
	writeInvalid(w, err.Error())
}
