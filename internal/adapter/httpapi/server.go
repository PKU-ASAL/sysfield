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
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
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
	ListCampaigns(ctx context.Context) ([]postgres.CampaignRow, error)
	TeamName(ctx context.Context, campaignID, teamID string) (string, error)
	ListEvents(ctx context.Context, assignmentID string) ([]postgres.EventRow, error)
	ListObservations(ctx context.Context, assignmentID string) ([]postgres.ObservationRow, error)
	ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error)
	ActivateAssignment(ctx context.Context, campaignID, teamID, assignmentID string) ([]string, error)
	ReadAccessCode(context.Context, string) (postgres.AccessCode, error)
	SaveAccessCode(context.Context, string, string, string, bool) (postgres.AccessCode, error)
	UpsertUsers(ctx context.Context, users []postgres.UserProfile) error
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
	AddTeam(ctx context.Context, masterKey []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error)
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

// scoreboardSource returns the CTFd leaderboard. It is the read half of the
// dashboard data the management console shows; nil means "not wired" and the
// scoreboard endpoint answers 503 rather than erroring on a missing dependency.
type scoreboardSource interface {
	Standings(ctx context.Context) ([]dashboards.Standing, error)
	TeamSolves(ctx context.Context, accountID int) ([]dashboards.Solve, error)
}

// slaSource returns the blackbox probe_success series the SLA view renders as
// uptime bars. Like scoreboardSource it is optional: a server built without
// WithDashboards reports the SLA endpoint as unconfigured.
type slaSource interface {
	ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]dashboards.ProbeSeries, error)
}

// ctfdSource is the CTFd admin/access client behind the contestant-package
// assembly. It is optional: without WithContestantPackage, the package and
// contestant endpoints answer 503.
type ctfdSource interface {
	EnsureScenario(context.Context, ctfd.ScenarioScoring) (map[string]int, error)
	ChallengeID(ctx context.Context, campaignID, revisionID string) (int, error)
	Access(ctx context.Context, challengeID int, username, password string) (ctfd.Bundle, error)
	Attempt(ctx context.Context, teamToken string, challengeID int, submission string) (string, error)
	EnsureCaptain(ctx context.Context, campaignID, teamID, teamName string) error
}

// teamTokenStore persists and reads the CTFd captain token and flag→challenge
// map the submit flow needs to score. It is separate from the CTFd client: the
// client only talks to CTFd, this store owns the row the package assembly
// writes and submit reads back.
type teamTokenStore interface {
	SaveTeamToken(ctx context.Context, assignmentID, token string, challenges map[string]int) error
	GetTeamToken(ctx context.Context, assignmentID string) (postgres.TeamToken, error)
}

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
	store      store
	observer   observer
	scenarios  scenarioReader
	publisher  publisher
	builder    builder
	archiver   archiver
	opener     opener
	resetter   resetter
	access     accessUseCase
	scoreboard scoreboardSource
	sla        slaSource
	ctfd       ctfdSource
	teamTokens teamTokenStore
	oauth      *oauthRuntime
	adminUser  string
	adminPass  string
	// cyberfieldPublicURL / ctfdPublicURL are the contestant-facing addresses
	// embedded into the submit-flag script (where the contestant reaches
	// cyberfieldd's verify-flag and CTFd's attempt endpoints).
	cyberfieldPublicURL string
	ctfdPublicURL       string
	masterKey           []byte
	mux                 *http.ServeMux
	auth                Middleware
}

// New assembles the consumer contract's handler. masterKey is the HMAC key
// verify-flag and the campaign build use case share; it is the same []byte
// that generated the stored canary digests.
func New(s store, o observer, sc scenarioReader, p publisher, b builder, a archiver, op opener, r resetter, access accessUseCase, teamTokens teamTokenStore, masterKey []byte) *Server {
	srv := &Server{store: s, observer: o, scenarios: sc, publisher: p, builder: b, archiver: a, opener: op, resetter: r, access: access, teamTokens: teamTokens, masterKey: masterKey}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /auth/oauth/login", srv.handleOAuthLogin)
	mux.HandleFunc("GET /auth/oauth/callback", srv.handleOAuthCallback)
	mux.HandleFunc("GET /auth/session", srv.handleAuthSession)
	mux.HandleFunc("POST /auth/select", srv.handleAuthSelect)
	mux.HandleFunc("POST /auth/logout", srv.handleAuthLogout)
	mux.HandleFunc("POST /auth/oauth/join", srv.handleOAuthJoin)

	// 开放的系统间调用（机器对机器）：verify-flag / ctfd-verify / 接入插件与
	// sla-collector / ctfd.py 依赖的解析与 grantAccess，不要求用户 token。
	mux.HandleFunc("POST /v1/verify-flag", srv.handleVerifyFlag)
	mux.HandleFunc("POST /v1/ctfd/verify", srv.handleCtfdVerify)
	mux.HandleFunc("POST /v1/scenarios", srv.handlePublishScenario)
	mux.HandleFunc("GET /v1/scenarios", srv.handleGetScenarioByShort)
	mux.HandleFunc("GET /v1/scenarios/{revision_id}", srv.handleGetScenario)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}", srv.handleGetCampaign)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams/{team_id}/assignments", srv.handleListAssignmentsForTeam)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams/{team_id}/scenarios/{revision_id}/assignment", srv.handleGetAssignmentByTriple)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}", srv.handleGetAssignment)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", srv.handleListObservations)
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/access", srv.handleGrantAccess)
	mux.HandleFunc("DELETE /v1/assignments/{assignment_id}/access", srv.handleRevokeAccess)

	// 鉴权
	mux.HandleFunc("POST /v1/auth/admin/login", srv.handleAdminLogin)

	// 管理控制台（requireAdmin）
	mux.HandleFunc("GET /v1/campaigns", srv.requireAdmin(srv.handleListCampaigns))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/assignments", srv.requireAdmin(srv.handleListAssignments))
	mux.HandleFunc("POST /v1/campaigns", srv.requireAdmin(srv.handleBuildCampaign))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/archive", srv.requireAdmin(srv.handleArchiveCampaign))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/scoring/sync", srv.requireAdmin(srv.handleSyncScoring))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/open", srv.requireAdmin(srv.handleOpenCampaign))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams", srv.requireAdmin(srv.handleListTeams))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams", srv.requireAdmin(srv.handleAddTeam))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/import", srv.requireAdmin(srv.handleImportTeams))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/access-code", srv.requireAdmin(srv.handleReadAccessCode))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/access-code/reset", srv.requireAdmin(srv.handleResetAccessCode))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/access-code", srv.requireAdmin(srv.handleGenerateAccessCode))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/reset", srv.requireAdmin(srv.handleResetAssignment))
	mux.HandleFunc("GET /v1/scoreboard", srv.requireAdmin(srv.handleScoreboard))
	mux.HandleFunc("GET /v1/scoreboard/history", srv.requireAdmin(srv.handleScoreboardHistory))
	mux.HandleFunc("GET /v1/sla", srv.requireAdmin(srv.handleSla))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/package", srv.requireAdmin(srv.handlePackage))
	mux.HandleFunc("POST /v1/admin/tokens", srv.requireAdmin(srv.handleMintToken))

	// 选手自助（requireContestant）
	mux.HandleFunc("GET /v1/contestant/me", srv.requireContestant(srv.handleContestantMe))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/package", srv.requireContestant(srv.handleContestantPackage))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/submit", srv.requireContestant(srv.handleContestantSubmit))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/activate", srv.requireContestant(srv.handleContestantActivate))
	mux.HandleFunc("GET /v1/contestant/scores", srv.requireContestant(srv.handleContestantScores))
	mux.HandleFunc("GET /v1/contestant/scoreboard", srv.requireContestant(srv.handleContestantScoreboard))
	mux.HandleFunc("GET /v1/contestant/scoreboard/history", srv.requireContestant(srv.handleContestantScoreboardHistory))
	mux.HandleFunc("GET /v1/contestant/sla", srv.requireContestant(srv.handleContestantSla))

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

// WithDashboards wires the two external dashboard data sources (CTFd and
// Prometheus). It is the same optional seam as WithAuth: the scoreboard and SLA
// routes are always registered, but answer 503 until a source is attached, so
// a server without upstream access is explicit about it rather than silently
// returning empty data.
func (s *Server) WithDashboards(scoreboard scoreboardSource, sla slaSource) *Server {
	s.scoreboard = scoreboard
	s.sla = sla
	return s
}

// WithContestantPackage wires the CTFd admin/access client plus the two
// contestant-facing URLs. It is the same optional seam as WithDashboards: the
// package and /v1/contestant/* routes are always registered, but answer 503 (or
// fail) until a client is attached.
func (s *Server) WithContestantPackage(ctfd ctfdSource, cyberfieldURL, ctfdURL string) *Server {
	s.ctfd = ctfd
	s.cyberfieldPublicURL = cyberfieldURL
	s.ctfdPublicURL = ctfdURL
	return s
}

// WithAdmin sets the administrator credentials login checks against.
func (s *Server) WithAdmin(user, password string) *Server {
	s.adminUser = user
	s.adminPass = password
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := http.Handler(s.mux)
	if s.auth != nil {
		h = s.auth(h)
	}
	h.ServeHTTP(w, r)
}
