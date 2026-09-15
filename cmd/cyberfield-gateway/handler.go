package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"crypto/sha256"
	"encoding/hex"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// assignmentReader is the minimal ownership lookup the gateway needs; the
// concrete postgres.Reader satisfies it.
type assignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (postgres.AssignmentRow, error)
}

// handler authenticates the contestant token, authorizes the request against
// assignment ownership, and reverse-proxies read-only observations reads: the
// metadata references to cyberfieldd, and the live telemetry to Loki. It holds
// no business logic — the upstreams still own their contracts.
type handler struct {
	sessions sessionReader
	reader   assignmentReader
	proxy    *httputil.ReverseProxy
	lokiURL  string
	client   *http.Client
}

// newHandler builds the gateway's mux. The GET method in each pattern is the
// read-only fence (non-GET requests answer 405 before any auth runs).
func newHandler(sessions sessionReader, reader assignmentReader, cyberfieldURL, lokiURL string) (http.Handler, error) {
	upstream, err := url.Parse(cyberfieldURL)
	if err != nil {
		return nil, err
	}
	h := &handler{
		sessions: sessions,
		reader:   reader,
		proxy:    httputil.NewSingleHostReverseProxy(upstream),
		lokiURL:  strings.TrimRight(lokiURL, "/"),
		client:   &http.Client{Timeout: 15 * time.Second},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", h.handleObservations)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/stream", h.handleObservationsStream)
	return mux, nil
}

// authorize validates the contestant token and that the assignment belongs to
// the token's team, returning the assignment row on success. Callers needing
// the row (to derive the topology name) use it; the plain reference handler
// only needs the ok.
func (h *handler) authorize(w http.ResponseWriter, r *http.Request) (postgres.AssignmentRow, bool) {
	cookie, err := r.Cookie("cyberfield_session")
	if err != nil {
		writeError(w, 401, errors.New("gateway: OAuth session required"))
		return postgres.AssignmentRow{}, false
	}
	sum := sha256.Sum256([]byte(cookie.Value))
	session, err := h.sessions.Session(r.Context(), hex.EncodeToString(sum[:]))
	if err != nil || session.CampaignID == "" {
		writeError(w, 401, errors.New("gateway: OAuth session required"))
		return postgres.AssignmentRow{}, false
	}
	campaignID, teamID := session.CampaignID, session.TeamID
	members, err := h.sessions.Memberships(r.Context(), session.User.StudentID)
	if err != nil {
		writeError(w, 503, err)
		return postgres.AssignmentRow{}, false
	}
	authorized := false
	for _, m := range members {
		if m.CampaignID == campaignID && m.TeamID == teamID {
			authorized = true
		}
	}
	if !authorized {
		writeError(w, 403, errors.New("gateway: membership revoked"))
		return postgres.AssignmentRow{}, false
	}
	row, err := h.reader.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("gateway: assignment not found"))
		return postgres.AssignmentRow{}, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return postgres.AssignmentRow{}, false
	}
	if row.Assignment.CampaignID != campaignID || row.Assignment.TeamID != teamID {
		writeError(w, http.StatusForbidden, errors.New("gateway: assignment does not belong to this team"))
		return postgres.AssignmentRow{}, false
	}
	return row, true
}

// handleObservations proxies the metadata reference read to cyberfieldd, which
// owns the observations contract.
func (h *handler) handleObservations(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r); !ok {
		return
	}
	h.proxy.ServeHTTP(w, r)
}

// handleObservationsStream proxies a live-telemetry read to Loki's LogQL
// query_range endpoint. The topology label is derived server-side and injected
// into the LogQL query — the caller cannot query another team's topology, only
// narrow by time range, limit, and event type.
func (h *handler) handleObservationsStream(w http.ResponseWriter, r *http.Request) {
	row, ok := h.authorize(w, r)
	if !ok {
		return
	}

	topology, err := campaign.DeriveTopologyName(
		row.Assignment.CampaignID, row.Assignment.TeamID,
		row.Assignment.ScenarioRevisionID, row.Assignment.Generation,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	labels := fmt.Sprintf(`topology="%s"`, topology)
	if et := r.URL.Query().Get("event_type"); et != "" {
		for _, char := range et {
			if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' || char == '.') {
				writeError(w, 400, errors.New("gateway: invalid event_type"))
				return
			}
		}
		labels += `, event_type=` + strconv.Quote(et)
	}

	query := "{" + labels + "}"

	lokiReq, err := http.NewRequestWithContext(r.Context(), http.MethodGet, h.lokiURL+"/loki/api/v1/query_range", nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	q := lokiReq.URL.Query()
	q.Set("query", query)
	for _, p := range []string{"start", "end", "limit"} {
		if v := r.URL.Query().Get(p); v != "" {
			q.Set(p, v)
		}
	}
	lokiReq.URL.RawQuery = q.Encode()

	resp, err := h.client.Do(lokiReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}

type sessionReader interface {
	Session(context.Context, string) (postgres.AuthSession, error)
	Memberships(context.Context, string) ([]postgres.AuthMembership, error)
}
