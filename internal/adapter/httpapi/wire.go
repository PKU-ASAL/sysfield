package httpapi

import "time"

// The types in this file are the JSON wire shapes of api/cyberfield.v1.yaml's
// component schemas. Field names mirror the contract exactly (snake_case); the
// three-valued ConditionStatus and the nullable outcome fields are the two
// places a naive struct would silently collapse what the contract requires
// kept apart, so both are carried as strings/pointers, never enums the
// encoding would guess at.

// assignmentSummary is components/schemas/AssignmentSummary. phase is the
// projected string, never a stored value.
type assignmentSummary struct {
	AssignmentID       string  `json:"assignment_id"`
	TeamID             string  `json:"team_id"`
	ScenarioRevisionID string  `json:"scenario_revision_id"`
	Phase              string  `json:"phase"`
	Outcome            *string `json:"outcome"`
	FailureClass       *string `json:"failure_class"`
	FailureMessage     *string `json:"failure_message"`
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
type assignmentDetail struct {
	AssignmentID       string      `json:"assignment_id"`
	CampaignID         string      `json:"campaign_id"`
	TeamID             string      `json:"team_id"`
	ScenarioRevisionID string      `json:"scenario_revision_id"`
	Phase              string      `json:"phase"`
	Outcome            *string     `json:"outcome"`
	FailureClass       *string     `json:"failure_class"`
	FailureMessage     *string     `json:"failure_message"`
	Conditions         []condition `json:"conditions"`
	Events             []event     `json:"events"`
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

// ctfdVerifyRequest is the body CTFd's HTTP flag type sends to the bridge:
// the submitted flag string under the field name CTFd uses.
type ctfdVerifyRequest struct {
	Flag string `json:"flag"`
}

// ctfdVerifyResult is the bare success/failure the bridge returns to CTFd.
type ctfdVerifyResult struct {
	Success bool `json:"success"`
}

// publishScenarioRequest is the body of POST /v1/scenarios: a bundle already
// read into path → base64 content. Each value is base64 because a bundle file
// may be binary; the handler decodes them back into bytes before handing the
// bundle to the publish use case.
type publishScenarioRequest struct {
	Files map[string]string `json:"files"`
}

// publishScenarioResult is the body of POST /v1/scenarios' 201 response. The
// revision_id is the content-addressed digest, reported twice (revision_id and
// digest) so a consumer can treat it as an identity and a checksum alike.
type publishScenarioResult struct {
	RevisionID string `json:"revision_id"`
	Digest     string `json:"digest"`
}

// scenarioByShortResult is the body of GET /v1/scenarios?short=: the scenario
// whose short matched, and its raw sla.yaml (metadata["sla"]), which the SLA
// collector parses. sla is empty when the scenario published no sla.yaml.
type scenarioByShortResult struct {
	RevisionID string `json:"revision_id"`
	SLA        string `json:"sla"`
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

// campaignTeam is one team in a campaign's roster.
type campaignTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// campaignScenario is one scenario in a campaign's roster.
type campaignScenario struct {
	RevisionID  string `json:"revision_id"`
	DisplayName string `json:"display_name"`
}

// campaignDetail is the body of GET /v1/campaigns/{id}: the campaign row plus
// its frozen team and scenario rosters.
type campaignDetail struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	State         string             `json:"state"`
	Disclosure    string             `json:"disclosure"`
	WindowOpenAt  time.Time          `json:"window_open_at"`
	WindowCloseAt time.Time          `json:"window_close_at"`
	Teams         []campaignTeam     `json:"teams"`
	Scenarios     []campaignScenario `json:"scenarios"`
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

// buildCampaignRequest is the body of POST /v1/campaigns: the roster to commit.
// Times are RFC3339 strings, decoded by encoding/json into time.Time.
type buildCampaignRequest struct {
	CampaignID      string                  `json:"campaign_id"`
	Name            string                  `json:"name"`
	Disclosure      string                  `json:"disclosure"`
	Teams           []buildCampaignTeam     `json:"teams"`
	Scenarios       []buildCampaignScenario `json:"scenarios"`
	WindowOpenAt    time.Time               `json:"window_open_at"`
	WindowCloseAt   time.Time               `json:"window_close_at"`
	ReadyDeadlineAt time.Time               `json:"ready_deadline_at"`
}

// buildCampaignTeam is one team in the roster.
type buildCampaignTeam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// buildCampaignScenario is one scenario in the roster.
type buildCampaignScenario struct {
	RevisionID  string `json:"revision_id"`
	DisplayName string `json:"display_name"`
}

// buildCampaignResult is the body of POST /v1/campaigns' 201 response.
type buildCampaignResult struct {
	CampaignID      string `json:"campaign_id"`
	AssignmentCount int    `json:"assignment_count"`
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
