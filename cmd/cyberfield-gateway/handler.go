package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/access"
)

// assignmentReader is the minimal ownership lookup the gateway needs; the
// concrete postgres.Reader satisfies it.
type assignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (postgres.AssignmentRow, error)
}

// handler authenticates the contestant token, authorizes the request against
// assignment ownership, and reverse-proxies read-only observations reads to the
// cyberfieldd upstream. It holds no business logic: the upstream still owns the
// observations contract.
type handler struct {
	masterKey []byte
	reader    assignmentReader
	proxy     *httputil.ReverseProxy
}

// newHandler builds the gateway's mux. P0 registers the observations read
// route only; the GET method in the pattern is the read-only fence (non-GET
// requests answer 405 before any auth runs).
func newHandler(masterKey []byte, reader assignmentReader, cyberfieldURL string) (http.Handler, error) {
	upstream, err := url.Parse(cyberfieldURL)
	if err != nil {
		return nil, err
	}
	h := &handler{
		masterKey: masterKey,
		reader:    reader,
		proxy:     httputil.NewSingleHostReverseProxy(upstream),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", h.handleObservations)
	return mux, nil
}

func (h *handler) handleObservations(w http.ResponseWriter, r *http.Request) {
	campaignID, teamID, ok := access.VerifyContestantToken(h.masterKey, bearerToken(r))
	if !ok {
		writeError(w, http.StatusUnauthorized, errors.New("gateway: invalid or missing contestant token"))
		return
	}

	row, err := h.reader.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("gateway: assignment not found"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if row.Assignment.CampaignID != campaignID || row.Assignment.TeamID != teamID {
		writeError(w, http.StatusForbidden, errors.New("gateway: assignment does not belong to this team"))
		return
	}

	h.proxy.ServeHTTP(w, r)
}

// bearerToken extracts the raw token after a case-insensitive "Bearer " prefix.
// It is a local copy of httpapi's unexported helper — the gateway is its own
// process and cannot import adapter-internal functions.
func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
