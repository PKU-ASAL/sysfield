// Package httpapi serves the consumer contract declared in
// api/cyberfield.v1.yaml: the readiness overview, the per-assignment detail
// with its event timeline, and verify-flag. It is an adapter — it speaks HTTP
// and JSON over the standard library, and depends inward on the postgres read
// layer and the sysbox observer, never the other way around.
//
// Readiness is projected, not read: no table stores a phase column
// (enforced by tests/architecture/schema_test.go), so every phase in every
// response is derived from what the sysbox observer reports right now.
package httpapi

import (
	"context"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/archive"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/open"
	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

// store is the read half of the database the handlers need. It is narrower
// than postgres.Reader on purpose: the handlers depend on these four methods
// only, so a test can substitute an in-memory fake without a database.
type store interface {
	ListAssignments(ctx context.Context, campaignID string) ([]postgres.AssignmentRow, error)
	GetAssignment(ctx context.Context, assignmentID string) (postgres.AssignmentRow, error)
	ListAssignmentsForTeam(ctx context.Context, campaignID, teamID string) ([]postgres.AssignmentRow, error)
	GetAssignmentByTriple(ctx context.Context, campaignID, teamID, revisionID string) (postgres.AssignmentRow, error)
	GetCampaignDetail(ctx context.Context, campaignID string) (postgres.CampaignDetailRow, error)
	ListEvents(ctx context.Context, assignmentID string) ([]postgres.EventRow, error)
	ListObservations(ctx context.Context, assignmentID string) ([]postgres.ObservationRow, error)
	ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error)
}

// observer reads one topology's current status, for phase projection. It is
// exactly the Observe half of reconcile.TopologyObserver; the HTTP layer never
// lists or mutates topologies, so it does not need the rest of that port.
type observer interface {
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)
}

// scenarioReader is the scenario read path: ListScenarios for the SLA
// reverse-look-up (a topology name embeds the short hash of its scenario
// revision id), and GetScenario for the full metadata + flag list a scoring
// platform needs to build its challenges.
type scenarioReader interface {
	ListScenarios(ctx context.Context) ([]scenario.Revision, error)
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

// publisher is the scenario publish use case as the HTTP layer sees it. The
// handler depends on the use case, not on the raw store or the sysbox client:
// it decodes and parses a bundle into the use case's inputs and lets the use
// case own validation, digest, and persistence.
type publisher interface {
	Publish(ctx context.Context, files scenario.BundleFiles, metadata map[string]string, flags []campaign.FlagSpec) (scenario.Revision, error)
}

// Compile-time assertion that the publish use case satisfies the publisher
// port this package declares. The handler must talk to the use case, never to
// the concrete store/sysbox adapters behind it.
var _ publisher = (*publish.UseCase)(nil)

// builder is the campaign build use case as the HTTP layer sees it. The handler
// decodes the roster JSON and lets the use case own validation, matrix
// expansion, canary derivation, and persistence.
type builder interface {
	Build(ctx context.Context, masterKey []byte, input buildcampaign.Input) (buildcampaign.Result, error)
}

// Compile-time assertion that the build use case satisfies the builder port.
// The handler depends on the use case interface, not on the raw store or a
// concrete sysbox client.
var _ builder = (*buildcampaign.UseCase)(nil)

// archiver is the campaign archive use case as the HTTP layer sees it. The
// handler only ever flips one campaign's state; the reconciler owns the
// cleanup that follows.
type archiver interface {
	Archive(ctx context.Context, campaignID string) (campaign.State, error)
}

// Compile-time assertion that the archive use case satisfies the archiver
// port. The handler must talk to the use case, never to the concrete store
// behind it.
var _ archiver = (*archive.UseCase)(nil)

// opener is the campaign open use case as the HTTP layer sees it: move a
// committed campaign to open so access credentials can be handed out. The
// handler only ever flips one campaign's state.
type opener interface {
	Open(ctx context.Context, campaignID string) (campaign.State, error)
}

// Compile-time assertion that the open use case satisfies the opener port.
var _ opener = (*open.UseCase)(nil)

// accessUseCase is the access orchestration as the HTTP layer sees it: grant a
// full credential, revoke a lease. The handler depends on the use case
// interface, not on the raw stores or the sysbox client behind it.
type accessUseCase interface {
	GrantAccess(ctx context.Context, assignmentID string) (appaccess.Grant, error)
	RevokeAccess(ctx context.Context, assignmentID string) error
}

// Compile-time assertion that the access use case satisfies the accessUseCase
// port. The handler must talk to the use case, never to the concrete stores.
var _ accessUseCase = (*appaccess.UseCase)(nil)

// resetter is the reset use case as the HTTP layer sees it: advance one
// assignment to the next generation, leaving the old topology for forensics.
type resetter interface {
	Reset(ctx context.Context, assignmentID string) (int, error)
}

// Compile-time assertion that the reset use case satisfies the resetter port.
var _ resetter = (*reset.UseCase)(nil)

// Middleware wraps the whole HTTP handler chain. It is the single place a
// future auth layer (e.g. JWT validation) hooks in — today nothing sets it, so
// every request passes through unauthenticated. A nil Server.auth means
// "open"; assigning a middleware via WithAuth turns that on without touching
// any individual route registration.
type Middleware func(http.Handler) http.Handler

// Server is the HTTP handler for the consumer contract. It holds no mutable
// state after construction, so a single instance may be shared across
// goroutines.
type Server struct {
	store     store
	observer  observer
	scenarios scenarioReader
	publisher publisher
	builder   builder
	archiver  archiver
	opener    opener
	resetter  resetter
	access    accessUseCase
	masterKey []byte
	mux       *http.ServeMux
	auth      Middleware
}

// New assembles the consumer contract's handler. masterKey is the HMAC key
// verify-flag and the campaign build use case share; it is the same []byte
// that generated the stored canary digests.
func New(s store, o observer, sc scenarioReader, p publisher, b builder, a archiver, op opener, r resetter, access accessUseCase, masterKey []byte) *Server {
	srv := &Server{store: s, observer: o, scenarios: sc, publisher: p, builder: b, archiver: a, opener: op, resetter: r, access: access, masterKey: masterKey}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}", srv.handleGetCampaign)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/assignments", srv.handleListAssignments)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams/{team_id}/assignments", srv.handleListAssignmentsForTeam)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams/{team_id}/scenarios/{revision_id}/assignment", srv.handleGetAssignmentByTriple)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}", srv.handleGetAssignment)
	mux.HandleFunc("POST /v1/verify-flag", srv.handleVerifyFlag)
	mux.HandleFunc("POST /v1/ctfd/verify", srv.handleCtfdVerify)
	mux.HandleFunc("POST /v1/scenarios", srv.handlePublishScenario)
	mux.HandleFunc("GET /v1/scenarios", srv.handleGetScenarioByShort)
	mux.HandleFunc("GET /v1/scenarios/{revision_id}", srv.handleGetScenario)
	mux.HandleFunc("POST /v1/campaigns", srv.handleBuildCampaign)
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/archive", srv.handleArchiveCampaign)
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/open", srv.handleOpenCampaign)
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/access", srv.handleGrantAccess)
	mux.HandleFunc("DELETE /v1/assignments/{assignment_id}/access", srv.handleRevokeAccess)

	mux.HandleFunc("POST /v1/assignments/{assignment_id}/reset", srv.handleResetAssignment)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", srv.handleListObservations)

	srv.mux = mux
	return srv
}

// WithAuth assigns the optional middleware that wraps every request. It is the
// seam for a future JWT/鉴权 layer: today nothing calls it, so the server is
// wide open; wiring a middleware here is the only change needed to turn auth
// on, without editing any route registration.
func (s *Server) WithAuth(m Middleware) *Server {
	s.auth = m
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := http.Handler(s.mux)
	if s.auth != nil {
		h = s.auth(h)
	}
	h.ServeHTTP(w, r)
}
