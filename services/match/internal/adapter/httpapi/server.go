// Package httpapi serves the consumer contract declared in
// api/sysfield.v1.yaml: the readiness overview, the per-assignment detail
// with its event timeline, and verify-flag. It is an adapter — it speaks HTTP
// and JSON over the standard library, consuming application query contracts
// and an observer port without depending on the persistence implementation.
//
// Readiness is projected, not read: no table stores a phase column
// (enforced by tests/architecture/schema_test.go), so every phase in every
// response is derived from what the sysbox observer reports right now.
package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/accesscode"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/admins"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/announcements"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/generationquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/submissionquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/teamprogress"
)

// Middleware adds transport instrumentation around the registered route policies.
type Middleware func(http.Handler) http.Handler

// Server is the HTTP handler for the consumer contract. It holds no mutable
// state after construction, so a single instance may be shared across
// goroutines.
type Server struct {
	bscore                    bs.Store
	teamNames                 *enrollment.Names
	teamProgress              teamprogress.Reader
	submissions               submissionquery.Reader
	scenarioRelease           releaseController
	environmentControl        environmentController
	generations               generationquery.Reader
	runtime                   runtimeJournal
	slaTargets                slatargets.Reader
	matches                   matches.Reader
	packageAccess             PackageAccess
	observationWriter         observationWriter
	observationHealth         observationHealthSource
	readiness                 func(context.Context) error
	instanceID                string
	runtimeID                 string
	admission                 *submissionAdmission
	budget                    *requestBudget
	authentication            authentication.Authenticator
	credentials               *credentials.Service
	packages                  *provision.Service
	campaigns                 campaignquery.Reader
	assignments               assignmentquery.Reader
	participants              campaignquery.ParticipantReader
	codes                     accesscode.Store
	observer                  observer
	inventory                 resourceusage.Inventory
	scenarios                 scenarioReader
	publisher                 publisher
	builder                   builder
	archiver                  archiver
	opener                    opener
	resetter                  resetter
	activator                 assignmentActivator
	access                    accessUseCase
	scoreboard                scoreboardSource
	sla                       slaSource
	scoring                   scoringService
	announcements             announcements.Store
	admins                    admins.Store
	users                     userApprovalStore
	archivedExports           archivedExportStore
	invitations               *enrollment.Invitations
	enrollment                enrollment.Store
	oauth                     *oauthRuntime
	sessions                  browserauth.Sessions
	local                     browserauth.LocalCredentials
	authMode                  string
	localRegistrationDisabled bool
	origin                    string
	secure                    bool
	// embedded into the submit-flag script (where the contestant reaches
	masterKey []byte
	mux       *http.ServeMux
	auth      Middleware
}

// New assembles the consumer contract's handler. masterKey is the HMAC key
// verify-flag and the campaign build use case share; it is the same []byte
// that generated the stored canary digests.
type Dependencies struct {
	BScore             bs.Store
	TeamNames          *enrollment.Names
	TeamProgress       teamprogress.Reader
	Submissions        submissionquery.Reader
	ScenarioRelease    releaseController
	EnvironmentControl environmentController
	Generations        generationquery.Reader
	// Runtime backs the administrator's view of where an environment runs and
	// what its newest runtime operation is waiting for.
	Runtime *RuntimeJournal
	Matches matches.Reader
	// SLATargets lets the SLA collector read where each worker's environments answer. Nil leaves the route out.
	SLATargets            slatargets.Reader
	PackageAccess         PackageAccess
	ObservationWriter     observationWriter
	ObservationHealth     observationHealthSource
	Readiness             func(context.Context) error
	InstanceID            string
	RuntimeID             string
	InternalTokens        authentication.Tokens
	Sessions              authentication.Sessions
	Credentials           *credentials.Service
	AssignmentCoordinator coordination.Coordinator
	Packages              provision.Repository
	Campaigns             campaignquery.Reader
	Assignments           assignmentquery.Reader
	Participants          campaignquery.ParticipantReader
	Codes                 accesscode.Store
	Observer              observer
	Inventory             resourceusage.Inventory
	Scenarios             scenarioReader
	Publisher             publisher
	Builder               builder
	Archiver              archiver
	Opener                opener
	Resetter              resetter
	Activator             assignmentActivator
	Access                accessUseCase
	Scoring               scoringService
	Announcements         announcements.Store
	Admins                admins.Store
	Users                 userApprovalStore
	ArchivedExports       archivedExportStore
	Invitations           *enrollment.Invitations
	Enrollment            enrollment.Store
	MasterKey             []byte
}

func New(d Dependencies) *Server {
	srv := &Server{bscore: d.BScore, environmentControl: d.EnvironmentControl, observationHealth: d.ObservationHealth, observationWriter: d.ObservationWriter, readiness: d.Readiness, instanceID: d.InstanceID, runtimeID: d.RuntimeID, campaigns: d.Campaigns, assignments: d.Assignments, participants: d.Participants, codes: d.Codes, observer: d.Observer, scenarios: d.Scenarios, publisher: d.Publisher, builder: d.Builder, archiver: d.Archiver, opener: d.Opener, resetter: d.Resetter, activator: d.Activator, access: d.Access, scoring: d.Scoring, announcements: d.Announcements, admins: d.Admins, users: d.Users, archivedExports: d.ArchivedExports, enrollment: d.Enrollment, masterKey: d.MasterKey}
	srv.scenarioRelease = d.ScenarioRelease
	srv.slaTargets = d.SLATargets
	srv.matches = d.Matches
	srv.generations = d.Generations
	if d.Runtime != nil {
		srv.runtime = d.Runtime
	}
	srv.inventory = d.Inventory
	srv.packageAccess = d.PackageAccess

	srv.authentication = authentication.Authenticator{Sessions: d.Sessions, Key: d.MasterKey, Internal: d.InternalTokens}
	srv.teamNames = d.TeamNames
	srv.teamProgress = d.TeamProgress
	srv.submissions = d.Submissions
	srv.budget = newRequestBudget()
	srv.admission = newSubmissionAdmission(64, 2)
	srv.invitations = d.Invitations
	srv.credentials = d.Credentials
	if d.Credentials != nil {
		srv.authentication.Tokens = d.Credentials
	}
	if d.Packages != nil {
		srv.packages = provision.NewWithReceipt(d.Packages, srv.validatePackage, srv.assemblePackageReceipt)
		if d.AssignmentCoordinator != nil {
			srv.packages.CoordinateWith(d.AssignmentCoordinator)
		}
	}
	public := http.NewServeMux()
	mux := http.NewServeMux()
	public.HandleFunc("GET /health", srv.handleHealth)
	public.HandleFunc("GET /ready", srv.handleReadiness)
	public.HandleFunc("GET /auth/oauth/login", srv.handleOAuthLogin)
	public.HandleFunc("GET /auth/oauth/callback", srv.handleOAuthCallback)
	public.HandleFunc("POST /auth/local/login", srv.handleLocalLogin)
	public.HandleFunc("POST /auth/local/register", srv.handleLocalRegister)
	public.HandleFunc("POST /auth/local/password", srv.handleLocalPasswordChange)
	public.HandleFunc("GET /auth/session", srv.handleAuthSession)
	public.HandleFunc("POST /auth/select", srv.handleAuthSelect)
	public.HandleFunc("POST /auth/logout", srv.handleAuthLogout)
	public.HandleFunc("POST /auth/team/join", srv.handleTeamJoin)
	public.HandleFunc("POST /auth/team/invitation", srv.handleTeamInvitation)
	public.HandleFunc("POST /auth/team/activate", srv.handleTeamActivate)
	public.HandleFunc("GET /v1/archive-exports/{export_id}/artifact", srv.handleDownloadArchivedExport)

	mux.HandleFunc("POST /v1/verify-flag", srv.requireAdmin(srv.handleVerifyFlag))
	mux.HandleFunc("PUT /v1/campaigns/{campaign_id}/scenario-release-rules", srv.requireAdmin(srv.handleReleaseRules))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/scenario-release", srv.requireAdmin(srv.handleReleaseMode))
	mux.HandleFunc("GET /v1/contestant/assignments/{assignment_id}/scenario", srv.requireAssignment(authorization.EnvironmentRead, srv.handleAssignmentScenario))
	mux.HandleFunc("POST /v1/scenarios", srv.requirePermission(authorization.ScenarioPublish, srv.handlePublishScenario))
	mux.HandleFunc("DELETE /v1/scenarios", srv.requireAdmin(srv.handleRemoveScenarios))
	if srv.slaTargets != nil {
		mux.HandleFunc("GET /v1/sla-targets", srv.requirePermission(authorization.SLATargetsRead, srv.handleSLATargets))
	}
	mux.HandleFunc("GET /v1/scenarios", srv.requirePermission(authorization.ScenarioRead, srv.handleGetScenarioByShort))
	mux.HandleFunc("GET /v1/scenarios/{revision_id}", srv.requireScenario(srv.handleGetScenario))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/scenarios/import", srv.requireAdmin(srv.handleImportCampaignScenarios))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/scenarios/retire", srv.requireAdmin(srv.handleRetireCampaignScenario))
	mux.HandleFunc("PUT /v1/campaigns/{campaign_id}/scenarios", srv.requireAdmin(srv.handleUpdateCampaignScenarios))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}", srv.requireCampaign(srv.handleGetCampaign))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/join", srv.handleCampaignJoin)
	mux.HandleFunc("GET /v1/contestant/campaigns", srv.handleContestantCampaigns)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams/{team_id}/assignments", srv.requireAdmin(srv.handleListAssignmentsForTeam))
	mux.HandleFunc("GET /v1/assignments/{assignment_id}", srv.requireAssignment(authorization.EnvironmentRead, srv.handleGetAssignment))
	mux.HandleFunc("POST /v1/observations/references", srv.handleRegisterObservation)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations/generations", srv.requireAssignment(authorization.ObservationsRead, srv.handleListGenerations))
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", srv.requireAssignment(authorization.ObservationsRead, srv.handleListObservations))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/access", srv.requireAdmin(srv.handleGrantAccess))
	mux.HandleFunc("DELETE /v1/assignments/{assignment_id}/access", srv.requireAdmin(srv.handleRevokeAccess))

	// 鉴权

	// 管理控制台（requireAdmin）
	mux.HandleFunc("GET /v1/platform/admins", srv.requireSuperAdmin(srv.handleListAdmins))
	mux.HandleFunc("GET /v1/platform/users", srv.requireAdmin(srv.handleListUsers))
	mux.HandleFunc("POST /v1/platform/registration-invitations", srv.requireAdmin(srv.handleIssueRegistrationInvite))
	mux.HandleFunc("PATCH /v1/platform/users/{user_id}/status", srv.requireAdmin(srv.handleSetUserStatus))
	mux.HandleFunc("POST /v1/platform/admins", srv.requireSuperAdmin(srv.handleInviteAdmin))
	mux.HandleFunc("GET /v1/platform/instance", srv.requireSuperAdmin(srv.handleInstance))
	mux.HandleFunc("DELETE /v1/platform/admins/{student_id}", srv.requireSuperAdmin(srv.handleRevokeAdmin))
	mux.HandleFunc("GET /v1/campaigns", srv.requireOperator(srv.handleListCampaigns))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/matches", srv.requireAdmin(srv.handleListMatches))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/matches", srv.requireAdmin(srv.handleCreatePairing))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/matches/{match_id}/observer", srv.requireAdmin(srv.handleSetMatchObserver))
	mux.HandleFunc("DELETE /v1/campaigns/{campaign_id}/matches/{match_id}/observer", srv.requireAdmin(srv.handleRevokeMatchObserver))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/assignments", srv.requireOperator(srv.handleListAssignments))
	mux.HandleFunc("POST /v1/campaigns", srv.requireOperator(srv.handleBuildCampaign))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/archive", srv.requireOperator(srv.handleArchiveCampaign))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/exports", srv.requireAdmin(srv.handleCreateArchivedExport))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/exports", srv.requireAdmin(srv.handleListArchivedExports))
	mux.HandleFunc("GET /v1/archive-exports/{export_id}", srv.requireAdmin(srv.handleGetArchivedExport))
	mux.HandleFunc("POST /v1/archive-exports/{export_id}/download-token", srv.requireAdmin(srv.handleIssueArchivedExportToken))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/open", srv.requireOperator(srv.handleOpenCampaign))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/teams", srv.requireOperator(srv.handleListTeams))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/announcements", srv.requireAdmin(srv.handleListAnnouncements))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/announcements", srv.requireAdmin(srv.handleCreateAnnouncement))
	mux.HandleFunc("GET /v1/contestant/campaigns/{campaign_id}/announcements", srv.requirePortal(authorization.PortalRead, srv.handleListContestantAnnouncements))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams", srv.requireOperator(srv.handleAddTeam))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/invitations", srv.requireAdmin(srv.handleBatchInvitations))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/{team_id}/invitations", srv.requireAdmin(srv.handleIssueTeamToken))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/{team_id}/sessions/revoke", srv.requireAdmin(srv.handleRevokeTeamSessions))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/import", srv.requireAdmin(srv.handleImportTeams))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/teams/import/preview", srv.requireAdmin(srv.handlePreviewTeams))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/access-code", srv.requireAdmin(srv.handleReadAccessCode))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/access-code/reset", srv.requireAdmin(srv.handleResetAccessCode))
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/access-code", srv.requireAdmin(srv.handleGenerateAccessCode))
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/reset-requests", srv.handleListReset)
	mux.HandleFunc("GET /v1/reset-requests/{request_id}", srv.handleGetReset)
	mux.HandleFunc("POST /v1/reset-requests/{request_id}/reject", srv.requireAdmin(srv.handleRejectReset))
	mux.HandleFunc("POST /v1/reset-requests/{request_id}/approve", srv.requireAdmin(srv.handleApproveReset))
	mux.HandleFunc("POST /v1/reset-requests/{request_id}/abandon", srv.requireAdmin(srv.handleAbandonReset))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/generations/{generation}/residue", srv.requireAdmin(srv.handleAcknowledgeResidue))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/reset", srv.handleResetAssignment)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/runtime", srv.requireRuntimeReader(srv.handleAssignmentRuntime))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/pause", srv.requireAdmin(srv.handlePauseEnvironment))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/resume", srv.requireAdmin(srv.handleResumeEnvironment))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/archive", srv.requireAdmin(srv.handleArchiveEnvironment))
	mux.HandleFunc("GET /v1/platform/submission-pressure", srv.requireAdmin(srv.handleSubmissionPressure))
	mux.HandleFunc("PATCH /v1/campaigns/{campaign_id}/teams/{team_id}", srv.requireAdmin(srv.handleTeamName))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/team-progress", srv.requireAdmin(srv.handleTeamProgress))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/submissions", srv.requireAdmin(srv.handleSubmissions))
	mux.HandleFunc("GET /v1/scoreboard/snapshot", srv.requireOperator(srv.handleScoreboardSnapshot))
	mux.HandleFunc("GET /v1/scoreboard", srv.requireOperator(srv.handleScoreboard))
	mux.HandleFunc("GET /v1/scoreboard/history", srv.requireOperator(srv.handleScoreboardHistory))
	mux.HandleFunc("GET /v1/platform/resource-history", srv.requireAdmin(srv.handleResourceHistory))
	mux.HandleFunc("GET /v1/platform/resource-usage", srv.requireAdmin(srv.handleResourceUsage))
	mux.HandleFunc("GET /v1/platform/resources", srv.requireAdmin(srv.handlePlatformResources))
	mux.HandleFunc("GET /v1/platform/observation-health", srv.requireAdmin(srv.handleObservationHealth))
	if d.Inventory != nil {
		mux.HandleFunc("GET /v1/assignments/{assignment_id}/resources", srv.requireAdmin(srv.handleAssignmentResources))
	}
	mux.HandleFunc("GET /v1/sla", srv.requireAdmin(srv.handleSla))
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/provision", srv.requireAdmin(srv.handlePackage))

	mux.HandleFunc("GET /v1/assignments/{assignment_id}/package", srv.requireAdmin(srv.handlePackage))
	mux.HandleFunc("GET /v1/contestant/assignments/{assignment_id}/package", srv.requirePortal(authorization.AccessDownload, srv.handleContestantPackage))
	// 选手自助（浏览器会话或选手端操作凭据）
	mux.HandleFunc("POST /v1/contestant/portal-package", srv.requireContestant(srv.handlePortalPackage))
	mux.HandleFunc("GET /v1/contestant/me", srv.requirePortal(authorization.PortalRead, srv.handleContestantMe))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/provision", srv.requirePortal(authorization.AccessDownload, srv.handleContestantPackage))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/submit", srv.requireFlagSubmitter(srv.handleContestantSubmit))
	mux.HandleFunc("GET /v1/contestant/assignments/{assignment_id}/progress", srv.requireFlagSubmitter(srv.handleFlagProgress))
	mux.HandleFunc("GET /v1/contestant/assignments/{assignment_id}/submissions", srv.requireFlagSubmitter(srv.handleFlagSubmissions))
	mux.HandleFunc("POST /v1/contestant/assignments/{assignment_id}/activate", srv.requirePortal(authorization.EnvironmentActivate, srv.handleContestantActivate))
	mux.HandleFunc("GET /v1/contestant/scores", srv.requirePortal(authorization.PortalRead, srv.handleContestantScores))
	mux.HandleFunc("GET /v1/contestant/scoreboard/snapshot", srv.requirePortal(authorization.PortalRead, srv.handleContestantScoreboardSnapshot))
	mux.HandleFunc("GET /v1/contestant/scoreboard", srv.requirePortal(authorization.PortalRead, srv.handleContestantScoreboard))
	mux.HandleFunc("GET /v1/contestant/scoreboard/history", srv.requirePortal(authorization.PortalRead, srv.handleContestantScoreboardHistory))
	mux.HandleFunc("GET /v1/contestant/sla", srv.requirePortal(authorization.PortalRead, srv.handleContestantSla))

	mux.HandleFunc("GET /v1/platform/service-credentials", srv.requireAdmin(srv.handleListServiceCredentials))
	mux.HandleFunc("POST /v1/platform/service-credentials/{credential_id}/revoke", srv.requireAdmin(srv.handleRevokeServiceCredential))
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/analysis/environments", srv.handleAnalysisDirectory)
	mux.HandleFunc("POST /v1/campaigns/{campaign_id}/b-score/config", srv.requireAdmin(srv.handleBScoreConfig))
	mux.HandleFunc("GET /v1/b-score/snapshot", srv.handleBScoreSnapshot)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/b-score/targets", srv.handleBScoreTargets)
	mux.HandleFunc("GET /v1/contestant/b-score/snapshot", srv.requirePortal(authorization.PortalRead, srv.handleContestantBScoreSnapshot))
	mux.HandleFunc("POST /v1/scoring-adjustments", srv.handleBScoreCommand)
	mux.HandleFunc("GET /v1/credentials", srv.handleListCredentials)
	mux.HandleFunc("POST /v1/credentials", srv.handleCreateCredential)
	mux.HandleFunc("DELETE /v1/credentials/{credential_id}", srv.handleRevokeCredential)
	public.Handle("/v1/", srv.authenticated(mux))
	srv.mux = public
	return srv
}

// WithAuth attaches optional transport middleware; route authorization remains mandatory.
func (s *Server) WithAuth(m Middleware) *Server {
	s.auth = m
	return s
}

// Prometheus). It is the same optional seam as WithAuth: the scoreboard and SLA
// routes are always registered, but answer 503 until a source is attached, so
// a server without upstream access is explicit about it rather than silently
// returning empty data.
func (s *Server) WithDashboards(scoreboard scoreboardSource, sla slaSource) *Server {
	s.scoreboard = scoreboard
	s.sla = sla
	return s
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := auditHeaders(s.mux)
	if s.auth != nil {
		h = s.auth(h)
	}
	h.ServeHTTP(w, r)
}
