package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core"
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

type Dependencies struct {
	Application Application
	Sandboxes   SandboxQueries
}

type server struct {
	application Application
	sandboxes   SandboxQueries
}

func NewServer(deps Dependencies) http.Handler {
	if deps.Application == nil || deps.Sandboxes == nil {
		panic("api dependencies must not be nil")
	}
	s := &server{application: deps.Application, sandboxes: deps.Sandboxes}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/scenarios/{scenario}/revisions", s.publishScenario)
	mux.HandleFunc("POST /v1/scenario-revisions/{revision}/prepare", s.prepareScenario)
	mux.HandleFunc("GET /v1/sandboxes", s.listSandboxes)
	mux.HandleFunc("GET /v1/sandboxes/{sandbox}", s.getSandbox)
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
	case errors.Is(err, core.ErrInvalidScenarioRevision), errors.Is(err, core.ErrInvalidSandbox):
		status, body = http.StatusBadRequest, errorEnvelope{Code: "invalid_request", Message: err.Error(), Details: nil}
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

func decodeError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorEnvelope{Code: "request_too_large", Message: "request body exceeds 2 MiB", Details: nil})
		return
	}
	writeInvalid(w, err.Error())
}
