package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

const (
	ingestPrefix      = "/internal/observation-ingest"
	referenceBodyMax  = 4096
	pushBodyMax       = 32 << 20
	ingestRelayedBody = 4096
)

var lokiTenant = regexp.MustCompile(`^[A-Za-z0-9._-]{1,150}$`)

// referenceWriter records that a topology has observations and returns the
// tenant its events belong to, derived from the control plane's own records.
type referenceWriter interface {
	RegisterObservation(context.Context, string) (string, error)
}

// ingest lets the observation consumer on a worker host feed the online view
// without holding a control-plane credential or reaching Loki directly. A
// worker's link token buys exactly two write operations: register a topology's
// observation reference, and push events to Loki. Nothing here reads, and it
// is separate from the user-facing routes, which stay read-only.
type ingest struct {
	identify   func(string) (string, bool)
	references referenceWriter
	lokiURL    string
	client     *http.Client
	mux        *http.ServeMux
}

func newIngest(workers []observationlink.Worker, references referenceWriter, lokiURL string, client *http.Client) http.Handler {
	return newIngestIdentified(observationlink.Identify(workers), references, lokiURL, client)
}

// newIngestIdentified takes the function that recognises a worker's token, so the set of workers can change
// while the gateway runs.
func newIngestIdentified(identify func(string) (string, bool), references referenceWriter, lokiURL string, client *http.Client) http.Handler {
	if client == nil {
		client = &http.Client{}
	}
	copied := *client
	copied.Timeout = 30 * time.Second
	copied.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	h := &ingest{identify: identify, references: references,
		lokiURL: strings.TrimRight(lokiURL, "/"), client: &copied, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST "+ingestPrefix+"/v1/observations/references", h.reference)
	h.mux.HandleFunc("POST "+ingestPrefix+"/loki/api/v1/push", h.push)
	return h
}

func (h *ingest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.identify(r.Header.Get("Authorization")); !ok {
		writeError(w, http.StatusUnauthorized, errors.New("ingest: worker link token required"))
		return
	}
	h.mux.ServeHTTP(w, r)
}

func (h *ingest) reference(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Topology string `json:"topology"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, referenceBodyMax))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Topology == "" {
		writeError(w, http.StatusBadRequest, errors.New("ingest: invalid observation reference"))
		return
	}
	// The worker names a topology; which Match it belongs to is decided here.
	tenant, err := h.references.RegisterObservation(r.Context(), input.Topology)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("ingest: unknown topology"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("ingest: observation reference unavailable"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"tenant_id": tenant})
}

func (h *ingest) push(w http.ResponseWriter, r *http.Request) {
	tenant := r.Header.Get("X-Scope-OrgID")
	if !lokiTenant.MatchString(tenant) {
		writeError(w, http.StatusBadRequest, errors.New("ingest: a single well-formed tenant is required"))
		return
	}
	request, err := http.NewRequestWithContext(r.Context(), http.MethodPost, h.lokiURL+"/loki/api/v1/push", http.MaxBytesReader(w, r.Body, pushBodyMax))
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("ingest: Loki unavailable"))
		return
	}
	// Only what Loki needs is passed on; the worker's token stays here.
	request.Header.Set("X-Scope-OrgID", tenant)
	request.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	if encoding := r.Header.Get("Content-Encoding"); encoding != "" {
		request.Header.Set("Content-Encoding", encoding)
	}
	response, err := h.client.Do(request)
	if err != nil {
		writeError(w, http.StatusBadGateway, errors.New("ingest: Loki unavailable"))
		return
	}
	defer response.Body.Close()
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(response.Body, ingestRelayedBody))
}
