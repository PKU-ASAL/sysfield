package httpapi

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"time"
)

// The types in this file are the JSON wire shapes of api/sysfield.v1.yaml's
// component schemas. Field names mirror the contract exactly (snake_case); the
// three-valued ConditionStatus and the nullable outcome fields are the two
// places a naive struct would silently collapse what the contract requires
// kept apart, so both are carried as strings/pointers, never enums the
// encoding would guess at.

// assignmentSummary is components/schemas/AssignmentSummary. phase is the
// projected string, never a stored value.
type assignmentSummary struct {
	MatchID        string           `json:"match_id,omitempty"`
	RedTeamID      string           `json:"red_team_id,omitempty"`
	RedTeamName    string           `json:"red_team_name,omitempty"`
	Release        release.Decision `json:"release"`
	AdminPaused    bool             `json:"admin_paused,omitempty"`
	AdminArchived  bool             `json:"admin_archived,omitempty"`
	SuspendPending bool             `json:"suspend_pending,omitempty"`
	CleanupState   string           `json:"cleanup_state,omitempty"`
	ControlVersion int64            `json:"control_version,omitempty"`

	Retired            bool      `json:"retired,omitempty"`
	TopologyName       string    `json:"topology_name"`
	SeatRole           string    `json:"seat_role,omitempty"`
	Generation         int       `json:"generation"`
	AssignmentID       string    `json:"assignment_id"`
	TeamID             string    `json:"team_id"`
	ScenarioRevisionID string    `json:"scenario_revision_id"`
	DisplayName        string    `json:"display_name"`
	Ordinal            int       `json:"ordinal"`
	ReadyDeadlineAt    time.Time `json:"ready_deadline_at"`
	Phase              string    `json:"phase"`
	Outcome            *string   `json:"outcome"`
	FailureClass       *string   `json:"failure_class"`
	FailureMessage     *string   `json:"failure_message"`
	Active             bool      `json:"active"`
}

// assignmentList is the body of GET /v1/campaigns/{id}/assignments.
type assignmentList struct {
	CampaignID  string              `json:"campaign_id"`
	ReadyCount  int                 `json:"ready_count"`
	FailedCount int                 `json:"failed_count"`
	Assignments []assignmentSummary `json:"assignments"`
}

// assignmentDetail is components/schemas/AssignmentDetail. Conditions is the
// sysbox observer's latest report, passed through verbatim; Events is the
// append-only timeline in ascending order.
type topologyNode struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	State   string `json:"state"`
}
type assignmentTopology struct {
	Name  string         `json:"name"`
	Nodes []topologyNode `json:"nodes"`
}
type assignmentDetail struct {
	AdminPaused    bool   `json:"admin_paused,omitempty"`
	AdminArchived  bool   `json:"admin_archived,omitempty"`
	SuspendPending bool   `json:"suspend_pending,omitempty"`
	CleanupState   string `json:"cleanup_state,omitempty"`
	ControlVersion int64  `json:"control_version,omitempty"`

	Retired            bool                `json:"retired,omitempty"`
	Topology           *assignmentTopology `json:"topology"`
	AssignmentID       string              `json:"assignment_id"`
	CampaignID         string              `json:"campaign_id"`
	TeamID             string              `json:"team_id"`
	ScenarioRevisionID string              `json:"scenario_revision_id"`
	ReadyDeadlineAt    time.Time           `json:"ready_deadline_at"`
	Phase              string              `json:"phase"`
	Outcome            *string             `json:"outcome"`
	FailureClass       *string             `json:"failure_class"`
	FailureMessage     *string             `json:"failure_message"`
	Conditions         []condition         `json:"conditions"`
	Events             []event             `json:"events"`
}

// condition is components/schemas/Condition. observed_at is deliberately
// absent: the sysbox contract carries it, but the consumer contract does not
// declare it, and nothing downstream consumes it here.
type condition struct {
	Type         string   `json:"type"`
	Status       string   `json:"status"`
	Reason       string   `json:"reason"`
	Message      string   `json:"message"`
	FailedChecks []string `json:"failed_checks"`
}

// event is components/schemas/Event.
type event struct {
	OccurredAt time.Time   `json:"occurred_at"`
	Actor      string      `json:"actor"`
	FromPhase  string      `json:"from_phase"`
	ToPhase    string      `json:"to_phase"`
	Reason     string      `json:"reason"`
	Message    string      `json:"message"`
	Observed   bool        `json:"observed"`
	Conditions []condition `json:"conditions"`
}

// observation is one entry of components/schemas/ObservationList. It carries
// an external reference to the observability system, never the raw events.
type observation struct {
	Source      string         `json:"source"`
	ExternalRef string         `json:"external_ref"`
	OccurredAt  time.Time      `json:"occurred_at"`
	Metadata    map[string]any `json:"metadata"`
}

// observationList is components/schemas/ObservationList.
type observationList struct {
	AssignmentID string        `json:"assignment_id"`
	Observations []observation `json:"observations"`
}

// verifyFlagRequest is components/schemas/VerifyFlagRequest.
type verifyFlagRequest struct {
	Value string `json:"value"`
}

// publishScenarioRequest is the body of POST /v1/scenarios: a bundle already
// read into path → base64 content. Each value is base64 because a bundle file
// may be binary; the handler decodes them back into bytes before handing the
// bundle to the publish use case.
type publishScenarioRequest struct {
	Files encodedBundleFiles `json:"files"`
}

// publishScenarioResult is the body of POST /v1/scenarios' 201 response. The
// revision_id is the content-addressed digest, reported twice (revision_id and
// digest) so a consumer can treat it as an identity and a checksum alike.
type publishScenarioResult struct {
	RevisionID string `json:"revision_id"`
	Digest     string `json:"digest"`
}

type removeScenariosRequest struct {
	RevisionIDs []string `json:"revision_ids"`
}

type removeScenariosResult struct {
	Removed []string `json:"removed"`
}

// scenarioByShortResult is the body of GET /v1/scenarios?short=: the scenario
// whose short matched, and its raw sla.yaml (metadata["sla"]), which the SLA
// collector parses. sla is empty when the scenario published no sla.yaml.
type scenarioByShortResult struct {
	RevisionID string `json:"revision_id"`
	SLA        string `json:"sla"`
}

// scenarioSummary is one scenario in the published-scenario list
// (GET /v1/scenarios without ?short=). It carries just enough for a build form
// to offer choices: the identity plus the author-facing name and difficulty.
type scenarioSummary struct {
	RevisionID  string    `json:"revision_id"`
	Name        string    `json:"name"`
	Difficulty  string    `json:"difficulty"`
	Substrate   string    `json:"substrate,omitempty"`
	PublishedAt time.Time `json:"published_at"`
}

// scenarioList is the body of GET /v1/scenarios without ?short=.
type scenarioList struct {
	Scenarios []scenarioSummary `json:"scenarios"`
}

// scenarioFlag is one canary flag in a scenario's declared list. name is the
// HCL secret variable name; node is placement metadata; value is the dynamic
// scoring seed.
type scenarioFlag struct {
	Name  string `json:"name"`
	Node  string `json:"node"`
	Value int    `json:"value"`
}

// scenarioDetail is the body of GET /v1/scenarios/{revision_id}: the scenario's
// full metadata plus its declared flags, projected from Revision.Metadata and
// the canary flag list.
type scenarioDetail struct {
	RevisionID  string         `json:"revision_id"`
	Name        string         `json:"name"`
	Difficulty  string         `json:"difficulty"`
	Description string         `json:"description"`
	TaskLow     string         `json:"task_low"`
	TaskMid     string         `json:"task_mid"`
	TaskHigh    string         `json:"task_high"`
	Flags       []scenarioFlag `json:"flags"`
}

// campaignSummary is one campaign in the campaign list (GET /v1/campaigns). It
// omits the team/scenario rosters — those only belong on the detail view.
type campaignSummary struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	State         string    `json:"state"`
	Disclosure    string    `json:"disclosure"`
	WindowOpenAt  time.Time `json:"window_open_at"`
	WindowCloseAt time.Time `json:"window_close_at"`
	CleanupState  string    `json:"cleanup_state"`
}

// campaignList is the body of GET /v1/campaigns.
type campaignList struct {
	Campaigns []campaignSummary `json:"campaigns"`
}

// campaignTeam is one team in a campaign's roster.
type campaignTeam struct {
	Email     string `json:"email,omitempty"`
	UserID    string `json:"user_id,omitempty"`
	Activated bool   `json:"activated,omitempty"`
	ID        string `json:"id"`
	Name      string `json:"name"`
}

// campaignScenario is one scenario in a campaign's roster.
type campaignScenario struct {
	Release     release.Rule `json:"release"`
	Ordinal     int          `json:"ordinal"`
	RevisionID  string       `json:"revision_id"`
	DisplayName string       `json:"display_name"`
}

// campaignDetail is the body of GET /v1/campaigns/{id}: the campaign row plus
// its frozen team and scenario rosters.
type campaignDetail struct {
	ScoringPolicy        campaign.ScoringPolicy `json:"scoring_policy"`
	Version              int64                  `json:"version"`
	RetiredScenarios     []retiredScenario      `json:"retired_scenarios"`
	ResetMax             int                    `json:"reset_max"`
	ResetCooldownSeconds int                    `json:"reset_cooldown_seconds"`
	ID                   string                 `json:"id"`
	Name                 string                 `json:"name"`
	State                string                 `json:"state"`
	Mode                 string                 `json:"mode"`
	Disclosure           string                 `json:"disclosure"`
	WindowOpenAt         time.Time              `json:"window_open_at"`
	WindowCloseAt        time.Time              `json:"window_close_at"`
	Teams                []campaignTeam         `json:"teams"`
	Scenarios            []campaignScenario     `json:"scenarios"`
}

// verifyFlagResult is components/schemas/VerifyFlagResult. The three owner
// fields are pointers so an invalid value serializes as null, exactly as the
// contract's nullable: true asks for — an absent match must not come back as
// empty strings that a scoring platform might mistake for a real (empty) id.
type verifyFlagResult struct {
	Valid              bool    `json:"valid"`
	TeamID             *string `json:"team_id"`
	AssignmentID       *string `json:"assignment_id"`
	ScenarioRevisionID *string `json:"scenario_revision_id"`
	FlagName           *string `json:"flag_name"`
	FlagValue          int     `json:"flag_value"`
}

// buildCampaignRequest is the body of POST /v1/campaigns: the campaign frame to
// commit. campaign_id is optional for browser clients; the use case generates
// it when omitted. Teams are added afterwards via POST /v1/campaigns/{id}/teams.
type buildCampaignRequest struct {
	CampaignID           string                  `json:"campaign_id"`
	Name                 string                  `json:"name"`
	Disclosure           string                  `json:"disclosure"`
	Mode                 string                  `json:"mode"`
	MaxTeams             int                     `json:"max_teams"`
	ResetMax             int                     `json:"reset_max"`
	ResetCooldownSeconds int                     `json:"reset_cooldown_seconds"`
	Scenarios            []buildCampaignScenario `json:"scenarios"`
	WindowOpenAt         time.Time               `json:"window_open_at"`
	WindowCloseAt        time.Time               `json:"window_close_at"`
}

// buildCampaignScenario is one scenario in the roster.
type buildCampaignScenario struct {
	Release     *release.Rule `json:"release,omitempty"`
	RevisionID  string        `json:"revision_id"`
	DisplayName string        `json:"display_name"`
}

// buildCampaignResult is the body of POST /v1/campaigns' 201 response.
type buildCampaignResult struct {
	ScoringSyncError string `json:"scoring_sync_error,omitempty"`
	CampaignID       string `json:"campaign_id"`
}

// archiveCampaignResult is the body of POST /v1/campaigns/{id}/archive's 200
// response. state is always "archived" on success — the use case returns the
// resulting state, and the handler echoes it rather than hardcoding the
// string a second time.
type archiveCampaignResult struct {
	CampaignID string `json:"campaign_id"`
	State      string `json:"state"`
}

// openCampaignResult is the body of POST /v1/campaigns/{id}/open's 200
// response. state is always "open" on success — the use case returns the
// resulting state, and the handler echoes it rather than hardcoding the string
// a second time.
type openCampaignResult struct {
	CampaignID string `json:"campaign_id"`
	State      string `json:"state"`
}

// resetAssignmentResult is the body of POST /v1/assignments/{id}/reset's 202
// response: the generation the assignment was advanced to. The old topology
// stays put for forensics.
type resetAssignmentResult struct {
	AssignmentID string `json:"assignment_id"`
	Generation   int    `json:"generation"`
}

// scoreboardMember is one account inside a team's scoreboard entry.
type scoreboardMember struct {
	Name  string `json:"name"`
	Score int    `json:"score"`
}

// scoreboardEntry carries explicit identities and the current display name.
type scoreboardEntry struct {
	Pos        int                `json:"pos"`
	Name       string             `json:"name"`
	CampaignID string             `json:"campaign_id"`
	TeamID     string             `json:"team_id"`
	TeamName   string             `json:"team_name"`
	Score      int                `json:"score"`
	ReachedAt  *time.Time         `json:"reached_at,omitempty"`
	Members    []scoreboardMember `json:"members"`
}

// scoreboardList is the body of GET /v1/scoreboard.
type scoreboardList struct {
	Standings []scoreboardEntry `json:"standings"`
}

// scorePoint is one point on a team's cumulative score line: a unix timestamp
// and the team's total score at that instant.
type scorePoint struct {
	T     int64 `json:"t"`
	Score int   `json:"score"`
}

// scoreSeries is one team's cumulative score over time, built from its solves.
type scoreSeries struct {
	Name       string       `json:"name"`
	CampaignID string       `json:"campaign_id"`
	TeamID     string       `json:"team_id"`
	TeamName   string       `json:"team_name"`
	Points     []scorePoint `json:"points"`
}

// scoreboardHistory is the body of GET /v1/scoreboard/history.
type scoreboardHistory struct {
	Series []scoreSeries `json:"series"`
}

// slaSegment is one contiguous run of a service being up or down within the
// SLA window. Consecutive equal samples are merged so the frontend draws one
// bar segment per run, not per probe.
type slaSegment struct {
	Up              bool    `json:"up"`
	DurationSeconds float64 `json:"duration_seconds"`
}

// slaService is one environment service's availability over the window. Uptime
// is the fraction of samples the service was reachable (0..1); empty samples
// yield zero segments and the frontend renders a "no data" bar.
type slaService struct {
	AverageResponseMS *float64     `json:"average_response_ms"`
	Service           string       `json:"service"`
	Node              string       `json:"node"`
	Uptime            float64      `json:"uptime"`
	Segments          []slaSegment `json:"segments"`
	Checks            []slaCheck   `json:"checks"`
}

// slaCheck is one raw probe heartbeat. It intentionally follows Kuma's core
// status-page shape: a timestamp and a normalized up/down status. Segments are
// retained for older clients, while new clients should render Checks.
type slaCheck struct {
	ResponseMS *float64 `json:"response_ms"`
	Timestamp  int64    `json:"timestamp"`
	Status     string   `json:"status"`
}

// slaEnvironment is one environment (team × scenario) in a campaign, grouped by
// its topology. A team may own several environments within one campaign, so
// grouping by team alone would merge services from different scenarios.
type slaEnvironment struct {
	Topology string       `json:"topology"`
	TeamID   string       `json:"team_id"`
	Services []slaService `json:"services"`
}

// slaResult is the body of GET /v1/sla.
type slaResult struct {
	CampaignID    string           `json:"campaign_id"`
	WindowSeconds int64            `json:"window_seconds"`
	Environments  []slaEnvironment `json:"environments"`
}

// addTeamRequest is the body of POST /v1/campaigns/{id}/teams. TeamID may be
// empty (auto-generated); Name is optional.
type addTeamRequest struct {
	TeamID string `json:"team_id"`
	Name   string `json:"name"`
}

// addTeamResult is the body of POST /v1/campaigns/{id}/teams' 200 response.
type addTeamResult struct {
	CampaignID string    `json:"campaign_id"`
	TeamID     string    `json:"team_id"`
	Name       string    `json:"name"`
	TeamToken  string    `json:"team_token,omitempty"`
	ExpiresAt  time.Time `json:"expires_at,omitempty"`
}

// importTeamsRequest is the body of POST /v1/campaigns/{id}/teams/import. CSV
// is roster text: column 1 the student id, column 2 an optional name.
type importTeamsRequest struct {
	IdempotencyKey string `json:"idempotency_key"`
	CSV            string `json:"csv"`
}

type previewTeamRow struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type previewTeamsResult struct {
	Rows []previewTeamRow `json:"rows"`
}

// importTeamsResult is the body of POST /v1/campaigns/{id}/teams/import' 200
// response. Failures is empty on full success and lists per-row errors otherwise.
type importTeamsResult struct {
	Invitations map[string]string `json:"invitations,omitempty"`
	CampaignID  string            `json:"campaign_id"`
	Imported    int               `json:"imported"`
	Total       int               `json:"total"`
	Failures    []string          `json:"failures,omitempty"`
	TeamTokens  map[string]string `json:"team_tokens,omitempty"`
}

// teamEntry is one team in the campaign's team list.
type teamEntry struct {
	CampaignID string `json:"campaign_id"`
	TeamID     string `json:"team_id"`
	Name       string `json:"name"`
}

// teamListResult is the body of GET /v1/campaigns/{id}/teams.
type teamListResult struct {
	Teams []teamEntry `json:"teams"`
}

// contestantMe is the body of GET /v1/contestant/me: the logged-in team's
// identity plus its assignments.
type contestantMe struct {
	CampaignID  string              `json:"campaign_id"`
	TeamID      string              `json:"team_id"`
	Name        string              `json:"name"`
	Assignments []assignmentSummary `json:"assignments"`
}

// contestantScore is one team's scoreboard row, filtered for the contestant's
// own team.
type contestantScore struct {
	Name       string `json:"name"`
	CampaignID string `json:"campaign_id"`
	TeamID     string `json:"team_id"`
	TeamName   string `json:"team_name"`
	Pos        int    `json:"pos"`
	Score      int    `json:"score"`
}

// packageResult is the body of the contestant-package endpoints: the WireGuard
// token and flag→challenge map are platform-internal (persisted by the package
// assembly, read back by submit), never handed to the agent.
type packageResult = provision.Package

type retiredScenario struct {
	Ordinal      int    `json:"ordinal"`
	RevisionID   string `json:"revision_id"`
	DisplayName  string `json:"display_name"`
	CleanupState string `json:"cleanup_state"`
}
