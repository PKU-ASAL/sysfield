package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/app/generationquery"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/pku-asal/cyberfield/internal/app/observationexport"
	"github.com/pku-asal/cyberfield/internal/app/query"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"strconv"
)

// assignmentReader is the minimal ownership lookup the gateway needs; the
// application read model keeps this independent of the storage implementation.
type assignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (assignmentquery.Assignment, error)
}

type generationReader interface {
	List(context.Context, string) ([]generationquery.Generation, error)
}

type matchGroupReader interface {
	ListGroups(context.Context, string) ([]matchgroups.Group, error)
}

// handler authenticates the contestant token, authorizes the request against
// assignment ownership, and reverse-proxies read-only observations reads: the
// metadata references to cyberfieldd, and the live telemetry to Loki. It holds
// no business logic — the upstreams still own their contracts.
type handler struct {
	auth          authentication.Authenticator
	reader        assignmentReader
	matchGroups   matchGroupReader
	generations   generationReader
	proxy         *httputil.ReverseProxy
	grafanaProxy  *httputil.ReverseProxy
	grafanaAdmin  grafanaProvisioner
	lokiURL       string
	client        *http.Client
	cursorKey     []byte
	exportService *observationexport.Service
}

// newHandler builds the gateway's mux. The GET method in each pattern is the
// read-only fence (non-GET requests answer 405 before any auth runs).
func newHandler(auth authentication.Authenticator, reader assignmentReader, cyberfieldURL, lokiURL string, exports ...observationexport.Reader) (http.Handler, error) {
	upstream, err := url.Parse(cyberfieldURL)
	if err != nil {
		return nil, err
	}
	h := &handler{
		generations: func() generationReader {
			if g, ok := reader.(generationReader); ok {
				return g
			}
			return nil
		}(),
		auth:   auth,
		reader: reader,
		matchGroups: func() matchGroupReader {
			if r, ok := reader.(matchGroupReader); ok {
				return r
			}
			return nil
		}(),
		proxy:   httputil.NewSingleHostReverseProxy(upstream),
		lokiURL: strings.TrimRight(lokiURL, "/"),
		client:  &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	if grafana, e := url.Parse(getenv("CYBERFIELD_GATEWAY_GRAFANA_URL", "http://grafana:3000")); e == nil {
		h.grafanaProxy = httputil.NewSingleHostReverseProxy(grafana)
		if password := getenv("CYBERFIELD_GATEWAY_GRAFANA_ADMIN_PASSWORD", ""); password != "" {
			h.grafanaAdmin = &grafanaAdmin{base: grafana.String(), user: getenv("CYBERFIELD_GATEWAY_GRAFANA_ADMIN_USER", "admin"), password: password, client: h.client}
		}
	}

	if len(exports) > 0 {
		h.exportService = observationexport.New(exports[0])
	}
	h.cursorKey = make([]byte, 32)
	if _, err := rand.Read(h.cursorKey); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", h.handleObservations)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/stream", h.handleObservationsStream)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/export", h.handleObservationExport)
	mux.HandleFunc("/grafana/", h.handleGrafana)
	return mux, nil
}

// authorize validates the contestant token and that the assignment belongs to
// the token's team, returning the assignment row on success. Callers needing
// the row (to derive the topology name) use it; the plain reference handler
// only needs the ok.
func (h *handler) authorizeAction(w http.ResponseWriter, r *http.Request, action string) (assignmentquery.Assignment, string, bool) {
	p, err := h.auth.Authenticate(r)
	if err != nil {
		status := 503
		if errors.Is(err, identity.ErrUnauthenticated) {
			status = 401
		}
		writeError(w, status, errors.New("gateway: authentication failed"))
		return assignmentquery.Assignment{}, "", false
	}
	row, err := h.reader.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("gateway: assignment not found"))
		return assignmentquery.Assignment{}, "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return assignmentquery.Assignment{}, "", false
	}
	resourceTeam := row.Assignment.BlueTeamID
	tenant := campaign.DeriveMatchGroupID(row.Assignment.CampaignID, row.Assignment.RedTeamID)
	// Blue observation authorization is Match-scoped. The legacy assignment
	// seat remains a compatibility fallback for rows written before match
	// groups were introduced, but a current group binding always wins.
	if h.matchGroups != nil && row.Assignment.RedTeamID != "" {
		groups, err := h.matchGroups.ListGroups(r.Context(), row.Assignment.CampaignID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("gateway: match authorization unavailable"))
			return assignmentquery.Assignment{}, "", false
		}
		hasRedGroup, found := false, false
		for _, group := range groups {
			if group.RedTeamID != row.Assignment.RedTeamID {
				continue
			}
			hasRedGroup = true
			for _, env := range group.Environments {
				if env.AssignmentID == row.Assignment.ID {
					resourceTeam = group.BlueTeamID
					tenant = group.ID
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if hasRedGroup && !found {
			writeError(w, http.StatusForbidden, errors.New("gateway: assignment has no Match membership"))
			return assignmentquery.Assignment{}, "", false
		}
	}
	if resourceTeam == "" && !p.IsAdmin() {
		writeError(w, http.StatusForbidden, errors.New("gateway: no blue seat authorized"))
		return assignmentquery.Assignment{}, "", false
	}

	if authorization.Check(p, action, identity.Bounds{CampaignID: row.Assignment.CampaignID, TeamID: resourceTeam, AssignmentID: row.Assignment.ID, Generation: row.Assignment.Generation}) != nil {
		writeError(w, http.StatusForbidden, errors.New("gateway: assignment does not belong to this team"))
		return assignmentquery.Assignment{}, "", false
	}
	return row, tenant, true
}

// handleObservations proxies the metadata reference read to cyberfieldd, which
// owns the observations contract.
func (h *handler) handleObservations(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := h.authorizeAction(w, r, authorization.ObservationsRead); !ok {
		return
	}
	h.proxy.ServeHTTP(w, r)
}

// handleObservationsStream proxies a live-telemetry read to Loki's LogQL
// query_range endpoint. The topology label is derived server-side and injected
// into the LogQL query — the caller cannot query another team's topology, only
// narrow by time range, limit, and event type.
func (h *handler) selectedGeneration(ctx context.Context, assignment string, current int, requested string) (int, error) {
	if requested == "" {
		return current, nil
	}
	g, err := strconv.Atoi(requested)
	if err != nil || g < 0 {
		return 0, errors.New("invalid generation")
	}
	if h.generations == nil {
		return 0, errors.New("generation directory unavailable")
	}
	rows, err := h.generations.List(ctx, assignment)
	if err != nil {
		return 0, err
	}
	for _, row := range rows {
		if row.Generation == g {
			return g, nil
		}
	}
	return 0, errors.New("unknown generation")
}

func (h *handler) handleObservationsStream(w http.ResponseWriter, r *http.Request) {
	row, tenant, ok := h.authorizeAction(w, r, authorization.ObservationsRead)
	if !ok {
		return
	}

	generation, err := h.selectedGeneration(r.Context(), r.PathValue("assignment_id"), row.Assignment.Generation, r.URL.Query().Get("generation"))
	if err != nil {
		writeError(w, 400, err)
		return
	}
	topology, err := campaign.DeriveTopologyName(
		row.Assignment.CampaignID, row.Assignment.TeamID,
		row.Assignment.ScenarioRevisionID, generation,
	)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	h.serveObservationPage(w, r, topology, tenant)
}

func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
}
