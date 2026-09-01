package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

const maxRequestBody = 2 << 20
const profileTokenHeader = "X-CyberField-Profile-Token"
const idempotencyKeyHeader = "Idempotency-Key"

type Application interface {
	PublishScenario(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error)
	PrepareScenario(context.Context, string, int) ([]string, error)
	ListScenarios(context.Context) ([]scenario.ScenarioRevision, error)
}

type SandboxQueries interface {
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
	ListSandboxes(context.Context) ([]sandbox.Sandbox, error)
}

type assignmentCompetitionQueries interface {
	GetCompetitionForAssignment(context.Context, string) (competition.Competition, error)
}

type initializationProjectionQueries interface {
	GetInitialization(context.Context, string, int64) (initialization.Initialization, error)
	ListGeneratedValueMetadata(context.Context, string, int64) ([]initialization.GeneratedValueMetadata, error)
}

type topologyMetadataQueries interface {
	GetRevisionTopologyMetadata(context.Context, string) (scenario.TopologyMetadata, error)
}

type observationManifestQueries interface {
	GetRevisionObservationManifest(context.Context, string) ([]byte, error)
}

type observationQueries interface {
	observation.Repository
}

type competitionPreflightRunner interface {
	Run(context.Context, string, int64) (competition.PreflightReport, error)
}

type Dependencies struct {
	Application          Application
	Sandboxes            SandboxQueries
	Destroyer            sandbox.SandboxDestroyRequestStore
	Ingress              *access.Service
	ProfileStore         access.AccessProfileStore
	Competition          competition.CompetitionRepository
	CompetitionState     assignmentCompetitionQueries
	CompetitionLifecycle interface {
		Create(context.Context, string, string, competition.CompetitionKind) (competition.Competition, error)
		Get(context.Context, string) (competition.Competition, error)
		List(context.Context) ([]competition.Competition, error)
		GetPreparationView(context.Context, string, string) (competition.PreparationView, error)
		GetPreparationByCompetition(context.Context, string) (competition.Preparation, error)
		RequestReplacement(context.Context, string, string, string) error
		Freeze(context.Context, string, int64) (competition.Competition, error)
		AddTeam(context.Context, string, string, int64) error
		AddChallenge(context.Context, string, string, int64) error
		SavePreflight(context.Context, string, competition.PreflightReport) error
		BeginPreparation(context.Context, string, int64, string) (competition.Preparation, error)
		MarkPreparationReady(context.Context, string, string, int64) (competition.Competition, error)
		Open(context.Context, string, int64) (competition.Competition, error)
		End(context.Context, string, int64) (competition.Competition, error)
		Destroy(context.Context, string, int64) (competition.Competition, error)
		Archive(context.Context, string, int64, bool) (competition.Competition, error)
		Discard(context.Context, string, int64) (competition.Competition, error)
	}
	CompetitionIdempotency  competition.IdempotencyStore
	CompetitionAbort        competitionAbortLifecycle
	CompetitionPreflight    competitionPreflightRunner
	CanarySubmissions       competition.SubmissionStore
	Connections             connectionManager
	ConnectionQueries       connectionQueries
	Topology                topologyMetadataQueries
	Observations            observationQueries
	ObservationRegistrar    competition.ObservationRegistrar
	AdminToken              string
	Health                  interface {
		Health(context.Context) error
	}
	Metrics interface {
		PrometheusMetrics(context.Context) (string, error)
	}
}

type connectionManager interface {
	Create(context.Context, string, string) (access.ConnectionResult, error)
	Rotate(context.Context, string, string) (access.ConnectionResult, error)
	Retry(context.Context, string, string) (access.ConnectionResult, error)
	Revoke(context.Context, string) (access.Connection, error)
}

type connectionQueries interface {
	GetConnection(context.Context, string) (access.Connection, error)
	GetConnectionByAssignment(context.Context, string) (access.Connection, error)
	ListConnections(context.Context) ([]access.Connection, error)
}

type server struct {
	application          Application
	sandboxes            SandboxQueries
	destroyer            sandbox.SandboxDestroyRequestStore
	ingress              *access.Service
	profileStore         access.AccessProfileStore
	competition          competition.CompetitionRepository
	competitionState     assignmentCompetitionQueries
	competitionLifecycle interface {
		Create(context.Context, string, string, competition.CompetitionKind) (competition.Competition, error)
		Get(context.Context, string) (competition.Competition, error)
		List(context.Context) ([]competition.Competition, error)
		GetPreparationView(context.Context, string, string) (competition.PreparationView, error)
		GetPreparationByCompetition(context.Context, string) (competition.Preparation, error)
		RequestReplacement(context.Context, string, string, string) error
		Freeze(context.Context, string, int64) (competition.Competition, error)
		AddTeam(context.Context, string, string, int64) error
		AddChallenge(context.Context, string, string, int64) error
		SavePreflight(context.Context, string, competition.PreflightReport) error
		BeginPreparation(context.Context, string, int64, string) (competition.Preparation, error)
		MarkPreparationReady(context.Context, string, string, int64) (competition.Competition, error)
		Open(context.Context, string, int64) (competition.Competition, error)
		End(context.Context, string, int64) (competition.Competition, error)
		Destroy(context.Context, string, int64) (competition.Competition, error)
		Archive(context.Context, string, int64, bool) (competition.Competition, error)
		Discard(context.Context, string, int64) (competition.Competition, error)
	}
	competitionIdempotency  competition.IdempotencyStore
	competitionAbort        competitionAbortLifecycle
	competitionPreflight    competitionPreflightRunner
	canarySubmissions       competition.SubmissionStore
	connections             connectionManager
	connectionQueries       connectionQueries
	topology                topologyMetadataQueries
	observations         observationQueries
	observationRegistrar competition.ObservationRegistrar
	adminToken              string
	healthProbe             interface {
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
	s := &server{application: deps.Application, sandboxes: deps.Sandboxes, destroyer: deps.Destroyer, ingress: deps.Ingress, profileStore: deps.ProfileStore, competition: deps.Competition, competitionState: deps.CompetitionState, competitionLifecycle: deps.CompetitionLifecycle, competitionIdempotency: deps.CompetitionIdempotency, competitionAbort: deps.CompetitionAbort, competitionPreflight: deps.CompetitionPreflight, canarySubmissions: deps.CanarySubmissions, connections: deps.Connections, connectionQueries: deps.ConnectionQueries, topology: deps.Topology, observations: deps.Observations, observationRegistrar: deps.ObservationRegistrar, adminToken: deps.AdminToken, healthProbe: deps.Health, metrics: deps.Metrics}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("GET /metrics", s.serveMetrics)
	mux.HandleFunc("POST /v1/scenarios/{scenario}/revisions", s.adminOnly(s.publishScenario))
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle", s.adminOnly(s.publishScenarioBundle))
	mux.HandleFunc("PUT /v1/scenarios/{scenario}/revisions/bundle/resolve", s.adminOnly(s.resolveScenarioBundle))
	mux.HandleFunc("GET /v1/admin/scenarios", s.adminOnly(s.listScenarios))
	mux.HandleFunc("GET /v1/admin/scenario-revisions/{revision}/topology", s.adminOnly(s.getRevisionTopology))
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
	if s.competitionLifecycle != nil {
		mux.HandleFunc("POST /v1/admin/competitions", s.createCompetition)
		mux.HandleFunc("GET /v1/admin/competitions", s.listCompetitions)
		mux.HandleFunc("GET /v1/admin/competitions/{competition}", s.getCompetition)
		mux.HandleFunc("GET /v1/admin/competitions/{competition}/preparations/{preparation}", s.getCompetitionPreparationView)
		mux.HandleFunc("GET /v1/admin/competitions/{competition}/preparation", s.getCompetitionPreparation)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/preparations/{preparation}/items/{item}/replace", s.replaceCompetitionPreparationItem)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/freeze", s.freezeCompetition)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/teams", s.addCompetitionTeam)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/challenges", s.addCompetitionChallenge)
		if s.competitionPreflight != nil {
			mux.HandleFunc("POST /v1/admin/competitions/{competition}/preflight/run", s.runCompetitionPreflight)
		}
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/prepare", s.beginCompetitionPreparation)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/ready", s.markCompetitionReady)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/open", s.openCompetition)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/end", s.endCompetition)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/destroy", s.destroyCompetition)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/archive", s.archiveCompetition)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/discard", s.discardCompetition)
	}
	if s.competitionAbort != nil {
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/preparations/{preparation}/abort", s.abortCompetitionPreparation)
		mux.HandleFunc("POST /v1/admin/competitions/{competition}/preparations/{preparation}/abort/retry", s.retryCompetitionPreparationAbort)
		mux.HandleFunc("GET /v1/admin/competitions/{competition}/preparations/{preparation}/abort/{operation}", s.getCompetitionPreparationAbort)
	}
	if s.competition != nil && s.connections != nil && s.connectionQueries != nil {
		mux.HandleFunc("POST /v1/admin/teams", s.createTeam)
		mux.HandleFunc("POST /v1/admin/teams/{team}/rotate-token", s.rotateTeamToken)
		mux.HandleFunc("POST /v1/admin/challenges", s.createChallenge)
		mux.HandleFunc("POST /v1/admin/assignments", s.createAssignment)
		mux.HandleFunc("GET /v1/admin/assignments", s.listAssignments)
		mux.HandleFunc("GET /v1/admin/competitions/{competition}/assignments", s.listCompetitionAssignments)
		if s.observations != nil && s.competitionState != nil {
			mux.HandleFunc("GET /v1/admin/assignments/{assignment}/observations", s.listAssignmentObservations)
		}
		mux.HandleFunc("GET /v1/admin/connections", s.listConnections)
		mux.HandleFunc("POST /v1/admin/connections/{connection}/retry", s.retryConnectionAsAdmin)
		mux.HandleFunc("POST /v1/admin/connections/{connection}/revoke", s.revokeConnectionAsAdmin)
		mux.HandleFunc("POST /v1/assignments/{assignment}/connection", s.createConnection)
		mux.HandleFunc("GET /v1/me/assignments", s.listMyAssignments)
		mux.HandleFunc("GET /v1/me/assignments/{assignment}", s.getMyAssignment)
		mux.HandleFunc("GET /v1/connections/{connection}", s.getConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/rotate", s.rotateConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/revoke", s.revokeConnection)
		mux.HandleFunc("POST /v1/connections/{connection}/profile", s.downloadConnectionProfile)
		mux.HandleFunc("GET /v1/connections/{connection}/profile/{token}", s.downloadConnectionProfile)
	}
	if s.competition != nil {
		mux.HandleFunc("GET /v1/admin/rooms/{assignment}", s.getAdminRoom)
		mux.HandleFunc("GET /v1/admin/rooms/{assignment}/events", s.streamAdminRoom)
	}
	if s.competition != nil && s.competitionState != nil && s.connectionQueries != nil {
		mux.HandleFunc("GET /v1/me/rooms/{assignment}", s.getTeamRoom)
		mux.HandleFunc("GET /v1/me/rooms/{assignment}/events", s.streamTeamRoom)
	}
	if s.competition != nil && s.canarySubmissions != nil {
		mux.HandleFunc("POST /v1/me/challenges/{challenge}/submissions", s.submitCanary)
	}
	return mux
}

type competitionAbortLifecycle interface {
	AbortPreparation(context.Context, competition.AbortPreparationCommand) (competition.AbortPreparationResult, error)
	RetryPreparationAbort(context.Context, competition.RetryPreparationAbortCommand) (competition.AbortPreparationResult, error)
	GetPreparationAbortStatus(context.Context, string, string, string) (competition.PreparationAbortStatus, error)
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

// competitionErrorCodes maps each operator-actionable competition sentinel to a
// stable envelope code. Errors absent from this table stay `internal_error`:
// they signal corrupt stored state or a wiring bug, which the caller cannot act
// on and whose text must not reach the response body.
//
// Only the sentinel's own message is emitted, never the wrapped chain, so
// context added by adapters (revision IDs, sandbox IDs, SQL text) cannot leak.
var competitionErrorCodes = []struct {
	err    error
	status int
	code   string
}{
	{competition.ErrCanaryUnavailable, http.StatusConflict, "canary_unavailable"},
	{competition.ErrCompetitionNotReady, http.StatusConflict, "competition_not_ready"},
	{competition.ErrCompetitionTransition, http.StatusConflict, "competition_transition"},
	{competition.ErrCompetitionNotPreflight, http.StatusConflict, "preflight_not_passed"},
	{competition.ErrCompetitionStillRunning, http.StatusConflict, "competition_still_running"},
	{competition.ErrPreparationNotRunning, http.StatusConflict, "preparation_not_running"},
	{competition.ErrPreparationItemFailed, http.StatusConflict, "preparation_item_failed"},
	{competition.ErrDuplicateMatrixItem, http.StatusConflict, "duplicate_matrix_item"},
	{competition.ErrInvalidCompetitionResource, http.StatusConflict, "invalid_competition_resource"},
	{competition.ErrInvalidCompetition, http.StatusBadRequest, "invalid_competition"},
	{competition.ErrInvalidPreparation, http.StatusBadRequest, "invalid_preparation"},
	{competition.ErrInvalidPreparationItem, http.StatusBadRequest, "invalid_preparation_item"},
	{competition.ErrInvalidCanarySubmission, http.StatusBadRequest, "invalid_canary_submission"},
	{competition.ErrInvalidAbortRequest, http.StatusBadRequest, "invalid_abort_request"},
	{competition.ErrPreparationItemNotFound, http.StatusNotFound, "not_found"},
}

func writeError(w http.ResponseWriter, err error) {
	status, body := http.StatusInternalServerError, errorEnvelope{Code: "internal_error", Message: "internal server error", Details: nil}
	switch {
	case errors.Is(err, sandbox.ErrNotFound), errors.Is(err, scenario.ErrNotFound):
		status, body = http.StatusNotFound, errorEnvelope{Code: "not_found", Message: "resource not found", Details: nil}
	case errors.Is(err, sandbox.ErrAlreadyExists), errors.Is(err, sandbox.ErrConflict):
		status, body = http.StatusConflict, errorEnvelope{Code: "conflict", Message: "resource conflict", Details: nil}
	default:
		var validation *RequestValidationError
		if errors.As(err, &validation) {
			status, body = http.StatusBadRequest, errorEnvelope{Code: "invalid_request", Message: validation.message, Details: validation.details}
			break
		}
		for _, mapping := range competitionErrorCodes {
			if errors.Is(err, mapping.err) {
				status, body = mapping.status, errorEnvelope{Code: mapping.code, Message: mapping.err.Error(), Details: nil}
				break
			}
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
