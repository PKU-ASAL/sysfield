package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
)

const maxRequestBody = 2 << 20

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
}

type server struct {
	application  Application
	sandboxes    SandboxQueries
	destroyer    core.SandboxDestroyRequestStore
	ingress      *ingress.Service
	profileStore core.AccessProfileStore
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
	s := &server{application: deps.Application, sandboxes: deps.Sandboxes, destroyer: deps.Destroyer, ingress: deps.Ingress, profileStore: deps.ProfileStore}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/scenarios/{scenario}/revisions", s.publishScenario)
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle", s.publishScenarioBundle)
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle/resolve", s.resolveScenarioBundle)
	mux.HandleFunc("POST /v1/scenario-revisions/{revision}/prepare", s.prepareScenario)
	mux.HandleFunc("GET /v1/sandboxes", s.listSandboxes)
	mux.HandleFunc("GET /v1/sandboxes/{sandbox}", s.getSandbox)
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/destroy", s.destroySandbox)
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/destroy/retry", s.retryDestroySandbox)
	mux.HandleFunc("POST /v1/sandboxes/{sandbox}/access-leases", s.createAccessLease)
	mux.HandleFunc("GET /v1/access-leases/{lease}", s.getAccessLease)
	mux.HandleFunc("POST /v1/access-leases/{lease}/revoke", s.revokeAccessLease)
	mux.HandleFunc("GET /v1/access-leases/{lease}/profile/{token}", s.downloadAccessProfile)
	return mux
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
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
