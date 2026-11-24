package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/generationquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"strconv"
)

// assignmentReader is the minimal ownership lookup the gateway needs; the
// application read model keeps this independent of the storage implementation.
type assignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (assignmentquery.Assignment, error)
}

type visibilityReader interface {
	GetVisibility(context.Context, string) (scenario.Visibility, error)
}

type generationReader interface {
	List(context.Context, string) ([]generationquery.Generation, error)
}

type matchGroupReader interface {
	ListMatches(context.Context, string) ([]matches.Match, error)
}

// handler authenticates the contestant token, authorizes the request against
// assignment ownership, and reverse-proxies read-only observations reads: the
// metadata references to sysfield-match, and the live telemetry to Loki. It holds
// no business logic — the upstreams still own their contracts.
type handler struct {
	auth          authentication.Authenticator
	reader        assignmentReader
	matches       matchGroupReader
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
func newHandler(auth authentication.Authenticator, reader assignmentReader, sysfieldURL, lokiURL string, cursorKey []byte, exports ...observationexport.Reader) (http.Handler, error) {
	if len(cursorKey) < minMasterKeyBytes {
		// Never fall back to a random key: it would silently bring back cursors that die on restart.
		return nil, errors.New("gateway: a stable cursor key of at least 32 bytes is required")
	}
	matches, ok := reader.(matchGroupReader)
	if !ok {
		return nil, errors.New("gateway: Match membership reader required")
	}
	upstream, err := url.Parse(sysfieldURL)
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
		auth:    auth,
		reader:  reader,
		matches: matches,
		proxy:   httputil.NewSingleHostReverseProxy(upstream),
		lokiURL: strings.TrimRight(lokiURL, "/"),
		client:  &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
	if grafana, e := url.Parse(getenv("SYSFIELD_GATEWAY_GRAFANA_URL", "http://grafana:3000")); e == nil {
		h.grafanaProxy = httputil.NewSingleHostReverseProxy(grafana)
		if password := getenv("SYSFIELD_GATEWAY_GRAFANA_ADMIN_PASSWORD", ""); password != "" {
			h.grafanaAdmin = &grafanaAdmin{base: grafana.String(), user: getenv("SYSFIELD_GATEWAY_GRAFANA_ADMIN_USER", "admin"), password: password, client: h.client}
		}
	}

	if len(exports) > 0 {
		h.exportService = observationexport.New(exports[0])
	}
	h.cursorKey = cursorKey
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", h.handleObservations)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/stream", h.handleObservationsStream)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/export", h.handleObservationExport)
	mux.HandleFunc("/grafana/", h.handleGrafana)
	return withAudit(mux), nil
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
	noteCaller(r, p)
	row, err := h.reader.GetAssignment(r.Context(), r.PathValue("assignment_id"))
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, errors.New("gateway: assignment not found"))
		return assignmentquery.Assignment{}, "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return assignmentquery.Assignment{}, "", false
	}
	analysis := authorization.CanAnalyzeObservations(p, row.Assignment.CampaignID) && (action == authorization.ObservationsRead || action == authorization.ObservationsExport)
	if row.Assignment.Retired && !p.IsAdmin() && !analysis {
		writeError(w, 403, errors.New("gateway: scenario has been removed"))
		return assignmentquery.Assignment{}, "", false
	}
	resourceTeam, tenant := "", ""
	// The current Match and its exact Assignment membership own observation access.
	{
		groups, err := h.matches.ListMatches(r.Context(), row.Assignment.CampaignID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("gateway: match authorization unavailable"))
			return assignmentquery.Assignment{}, "", false
		}
		found := false
		for _, group := range groups {
			if group.RedTeamID != row.Assignment.RedTeamID {
				continue
			}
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
		if !found {
			writeError(w, http.StatusForbidden, errors.New("gateway: assignment has no Match membership"))
			return assignmentquery.Assignment{}, "", false
		}
	}
	if resourceTeam == "" && !p.IsAdmin() && !analysis {
		writeError(w, http.StatusForbidden, errors.New("gateway: no blue seat authorized"))
		return assignmentquery.Assignment{}, "", false
	}

	if !analysis && authorization.Check(p, action, identity.Bounds{CampaignID: row.Assignment.CampaignID, TeamID: resourceTeam, AssignmentID: row.Assignment.ID, Generation: row.Assignment.Generation}) != nil {
		writeError(w, http.StatusForbidden, errors.New("gateway: assignment does not belong to this team"))
		return assignmentquery.Assignment{}, "", false
	}
	if !p.IsAdmin() && !analysis {
		if err = row.Release.Check(); err != nil {
			writeError(w, http.StatusForbidden, err)
			return assignmentquery.Assignment{}, "", false
		}
	}
	if !h.authorizeVisibility(w, r, row.Assignment.ScenarioRevisionID, p.IsAdmin() || analysis) {
		return assignmentquery.Assignment{}, "", false
	}
	return row, tenant, true
}

// handleObservations proxies the metadata reference read to sysfield-match, which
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
	topology, err := row.Assignment.TopologyForGeneration(generation)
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

func (h *handler) authorizeVisibility(w http.ResponseWriter, r *http.Request, revision string, admin bool) bool {
	reader, ok := h.reader.(visibilityReader)
	if !ok {
		writeError(w, 503, errors.New("visibility reader unavailable"))
		return false
	}
	policy, err := reader.GetVisibility(r.Context(), revision)
	if err != nil {
		writeError(w, 503, errors.New("visibility policy unavailable"))
		return false
	}
	if policy.AdminOnlyObservation && !admin {
		writeError(w, 403, errors.New("observations require administrator"))
		return false
	}
	return true
}
