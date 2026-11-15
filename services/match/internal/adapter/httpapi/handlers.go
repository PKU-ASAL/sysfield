package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

// handleHealth answers the liveness probe. There is no readiness check here:
// whether the database or sysbox is reachable is a question for a later probe,
// not for "is the process up".
func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleListAssignments projects the readiness overview for one campaign. The
// projection is the whole point: each assignment's phase is derived from the
// sysbox observer's current report, and ready_count/failed_count are tallied
// from those projections for current active assignments. Retired and inactive
// assignments remain in the list without contributing to those counts.
func (s *Server) handleListAssignments(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	rows, err := s.assignments.ListAssignments(r.Context(), campaignID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	summaries := make([]assignmentSummary, 0, len(rows))
	readyCount, failedCount := 0, 0
	for _, row := range rows {
		phase, _, err := s.observeAssignment(r.Context(), row.Assignment)
		if err != nil {
			// One topology that cannot be observed makes the overview
			// uncomputable; reporting it as a 500 is more honest than
			// inventing a "gone" for a topology that exists but is
			// unreachable.
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if row.Assignment.Active && !row.Assignment.Retired {
			switch phase {
			case string(campaign.PhaseReady):
				readyCount++
			case string(campaign.PhaseFailed):
				failedCount++
			}
		}
		summary := summarize(row.Assignment, phase, row.DisplayName, row.Ordinal)
		summary.Release = row.Release
		summaries = append(summaries, summary)
	}

	writeJSON(w, http.StatusOK, assignmentList{
		CampaignID:  campaignID,
		ReadyCount:  readyCount,
		FailedCount: failedCount,
		Assignments: summaries,
	})
}

// handleListAssignmentsForTeam returns one team's environments within a
// campaign. It exists for a scoring/access layer that knows the team but not
// its assignment ids: the response is the same assignmentList shape as the
// whole-campaign overview, filtered to one team.
func (s *Server) handleListAssignmentsForTeam(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")
	teamID := r.PathValue("team_id")

	rows, err := s.assignments.ListAssignmentsForTeam(r.Context(), campaignID, teamID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	summaries := make([]assignmentSummary, 0, len(rows))
	readyCount, failedCount := 0, 0
	for _, row := range rows {
		phase, _, err := s.observeAssignment(r.Context(), row.Assignment)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		if row.Assignment.Active && !row.Assignment.Retired {
			switch phase {
			case string(campaign.PhaseReady):
				readyCount++
			case string(campaign.PhaseFailed):
				failedCount++
			}
		}
		summary := summarize(row.Assignment, phase, row.DisplayName, row.Ordinal)
		summary.Release = row.Release
		summaries = append(summaries, summary)
	}

	writeJSON(w, http.StatusOK, assignmentList{
		CampaignID:  campaignID,
		ReadyCount:  readyCount,
		FailedCount: failedCount,
		Assignments: summaries,
	})
}

// handleGetAssignmentByTriple returns the single assignment one team owns for
// one scenario revision within a campaign. It is the access layer's key: given
// "team X, scenario Y", resolve the assignment id that grantAccess needs. The
// triple is unique by construction (DeriveAssignmentID).
func (s *Server) handleGetAssignmentByTriple(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")
	teamID := r.PathValue("team_id")
	revisionID := r.PathValue("revision_id")

	row, err := s.assignments.GetAssignmentByTriple(r.Context(), campaignID, teamID, revisionID)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	phase, _, err := s.observeAssignment(r.Context(), row.Assignment)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	summary := summarize(row.Assignment, phase, row.DisplayName, row.Ordinal)
	summary.Release = row.Release
	writeJSON(w, http.StatusOK, summary)
}

// handleListCampaigns returns every campaign as a flat list, ordered by id,
// without their team/scenario rosters. It backs the management console's
// overview: an operator sees all campaigns at a glance and drills into one via
// GET /v1/campaigns/{id}.
func (s *Server) handleListCampaigns(w http.ResponseWriter, r *http.Request) {
	rows, err := s.campaigns.ListCampaigns(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	summaries := make([]campaignSummary, 0, len(rows))
	e2eOnly := isE2EOperator(authentication.Principal(r.Context()))
	for _, row := range rows {
		if e2eOnly && !strings.HasPrefix(row.ID, "e2e-") {
			continue
		}
		summaries = append(summaries, campaignSummary{
			ID:            row.ID,
			Name:          row.Name,
			State:         string(row.State),
			Disclosure:    row.Disclosure,
			WindowOpenAt:  row.WindowOpenAt,
			WindowCloseAt: row.WindowCloseAt,
			CleanupState:  row.CleanupState,
		})
	}
	writeJSON(w, http.StatusOK, campaignList{Campaigns: summaries})
}

// handleGetCampaign returns one campaign's row plus its frozen team and
// scenario rosters. It backs the scoring platform's bootstrap and any dashboard
// that needs to show what a campaign committed to, without reading campaign
// YAML off disk.
func (s *Server) handleGetCampaign(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	detail, err := s.campaigns.GetCampaignDetail(r.Context(), campaignID)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	out := campaignDetail{
		Version:          detail.Campaign.Version,
		RetiredScenarios: make([]retiredScenario, 0, len(detail.RetiredScenarios)),
		ID:               detail.Campaign.ID,
		Name:             detail.Campaign.Name,
		State:            string(detail.Campaign.State),
		Mode:             string(detail.Campaign.Mode),
		Disclosure:       detail.Campaign.Disclosure,
		WindowOpenAt:     detail.Campaign.WindowOpenAt,
		WindowCloseAt:    detail.Campaign.WindowCloseAt,
		ScoringPolicy:    detail.Campaign.ScoringPolicy,
		ResetMax:         detail.Campaign.ResetMax, ResetCooldownSeconds: detail.Campaign.ResetCooldownSeconds,
		Teams:     make([]campaignTeam, 0, len(detail.Teams)),
		Scenarios: make([]campaignScenario, 0, len(detail.Scenarios)),
	}
	for _, t := range detail.Teams {
		team := campaignTeam{ID: t.ID, Name: t.Name}
		if authentication.Principal(r.Context()).IsAdmin() {
			team.Email = t.Email
			team.UserID = t.UserID
			team.Activated = t.Activated
		}
		out.Teams = append(out.Teams, team)
	}
	for _, sc := range detail.RetiredScenarios {
		out.RetiredScenarios = append(out.RetiredScenarios, retiredScenario{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName, CleanupState: sc.CleanupState, Ordinal: sc.Ordinal})
	}
	for _, sc := range detail.Scenarios {
		out.Scenarios = append(out.Scenarios, campaignScenario{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName, Ordinal: sc.Ordinal, Release: sc.Release})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleGetAssignment returns one assignment's detail: the projected phase,
// the sysbox observer's latest conditions verbatim, and the event timeline.
func (s *Server) handleGetAssignment(w http.ResponseWriter, r *http.Request) {
	assignmentID := r.PathValue("assignment_id")

	row, err := s.authorizedAssignment(r)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	events, err := s.assignments.ListEvents(r.Context(), assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	name, err := row.Assignment.TopologyForGeneration(row.Assignment.Generation)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	var status *campaign.TopologyStatus
	if row.Assignment.Active || row.Assignment.Outcome != nil {
		status, err = s.observer.Observe(r.Context(), name)
		if err != nil {
			writeError(w, 502, err)
			return
		}
	}
	var conditions []condition
	var topology *assignmentTopology
	if status != nil {
		conditions = toConditions(status)
		topology = &assignmentTopology{Name: name, Nodes: []topologyNode{}}
		for _, node := range status.Nodes {
			topology.Nodes = append(topology.Nodes, topologyNode{Name: node.Name, Address: node.Address, State: node.State})
		}
	}
	phase := projectPhase(status)
	if !row.Assignment.Active && row.Assignment.Outcome == nil {
		phase = "queued"
	}

	a := row.Assignment

	// entry-only scenarios hide every non-entry node (and raw conditions and
	// events) from contestant and agent callers; admins keep the full view.
	policy, err := s.assignmentVisibility(r, a.ScenarioRevisionID)
	if err != nil {
		writeError(w, 503, errors.New("visibility policy unavailable"))
		return
	}
	if policy.EntryOnly && !authentication.Principal(r.Context()).IsAdmin() {
		if topology != nil {
			hidden := &assignmentTopology{Name: topology.Name, Nodes: []topologyNode{}}
			for _, node := range topology.Nodes {
				if policy.IsEntry(node.Name) {
					hidden.Nodes = append(hidden.Nodes, topologyNode{Name: node.Name, Address: node.Address, State: node.State})
				}
			}
			topology = hidden
		}
		conditions = nil
		events = nil
	}

	writeJSON(w, http.StatusOK, assignmentDetail{
		Retired:     a.Retired,
		AdminPaused: a.AdminPaused, AdminArchived: a.AdminArchived, SuspendPending: a.SuspendPending, CleanupState: a.CleanupState, ControlVersion: a.ControlVersion,
		Topology:           topology,
		AssignmentID:       a.ID,
		CampaignID:         a.CampaignID,
		TeamID:             a.TeamID,
		ScenarioRevisionID: a.ScenarioRevisionID,
		ReadyDeadlineAt:    a.ReadyDeadlineAt,
		Phase:              phase,
		Outcome:            nullableOutcome(a.Outcome),
		FailureClass:       nullableString(string(a.FailureClass)),
		FailureMessage:     nullableString(a.FailureMessage),
		Conditions:         conditions,
		Events:             toEvents(events),
	})
}

// handleListObservations returns one assignment's observation references. Each
// entry is bounded metadata plus an external reference — raw sensor events stay
// in the external observability system (docs/design/observability-sensor.md).
func (s *Server) handleListObservations(w http.ResponseWriter, r *http.Request) {
	assignmentID := r.PathValue("assignment_id")

	if _, err := s.authorizedAssignment(r); err != nil {
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	rows, err := s.assignments.ListObservations(r.Context(), assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, observationList{
		AssignmentID: assignmentID,
		Observations: toObservations(rows),
	})
}

// handleVerifyFlag resolves a submitted value to its owning assignment. It
// answers which team the value belongs to, not merely whether it is valid —
// that is what lets a scoring platform detect flag-sharing, and it is why the
// endpoint searches every canary digest rather than one named assignment.
func (s *Server) handleVerifyFlag(w http.ResponseWriter, r *http.Request) {
	var req verifyFlagRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Value == "" {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: verify-flag requires a non-empty value"))
		return
	}

	result, _, err := s.identifyValue(r.Context(), req.Value)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// identifyValue resolves a submitted plaintext to its owning assignment. It
// returns the full verifyFlagResult plus whether the value matched a canary at
// all: ok=false means the value is not any known flag (a normal miss), while a
// non-nil error means the store could not be read (a data-path failure).
// (scenario, flag) pairing constraint without duplicating the digest search.
func (s *Server) identifyValue(ctx context.Context, value string) (verifyFlagResult, bool, error) {
	candidates, err := s.assignments.ListCanaryCandidates(ctx)
	if err != nil {
		return verifyFlagResult{}, false, err
	}

	assignmentID, flagName, ok := canary.Identify(s.masterKey, canary.Value(value), candidates)
	if !ok {
		return verifyFlagResult{Valid: false}, false, nil
	}

	row, err := s.assignments.GetAssignment(ctx, assignmentID)
	if err != nil {
		// A canary row always references a live assignment (foreign key), so
		// this is a data-integrity failure, not a normal miss.
		return verifyFlagResult{}, false, err
	}

	teamID := row.Assignment.RedTeamID
	if teamID == "" {
		return verifyFlagResult{}, false, errors.New("flag target has no Match red seat")
	}
	revisionID := row.Assignment.ScenarioRevisionID
	flagValue := 0
	for _, f := range row.Assignment.CanaryFlags {
		if f.Name == flagName {
			flagValue = f.Value
			break
		}
	}
	return verifyFlagResult{
		Valid:              true,
		TeamID:             &teamID,
		AssignmentID:       &assignmentID,
		ScenarioRevisionID: &revisionID,
		FlagName:           &flagName,
		FlagValue:          flagValue,
	}, true, nil
}

// observeAssignment derives the assignment's current-generation topology name
// the same way the convergence loop does, then projects its phase from the
// sysbox observer's report. It returns the projected phase string and the
// observer's conditions verbatim for the detail view.
func (s *Server) observeAssignment(ctx context.Context, a campaign.Assignment) (string, []condition, error) {
	// An inactive assignment is waiting for its red team's active slot. Its
	// topology has not started, so absence here means queued rather than gone.
	if !a.Active && a.Outcome == nil {
		return "queued", []condition{}, nil
	}
	name, err := a.TopologyForGeneration(a.Generation)
	if err != nil {
		return "", nil, err
	}
	status, err := s.observer.Observe(ctx, name)
	if err != nil {
		return "", nil, err
	}
	return projectPhase(status), toConditions(status), nil
}

// projectPhase maps an observed topology status onto the four-phase enum the
// consumer contract exposes (converging / ready / failed / gone). An absent
// topology is "gone"; a destroying topology is still in transition and reads
// as "converging" to a consumer, because the contract has no destroying
// bucket and "converging" is the only non-terminal state that is truthful. A
// destroyed topology (resources released, metadata retained) also reads as
// "gone" to a consumer: the environment no longer exists.
func projectPhase(status *campaign.TopologyStatus) string {
	if status == nil {
		return string(campaign.PhaseGone)
	}
	switch status.Phase {
	case campaign.PhaseReady:
		return string(campaign.PhaseReady)
	case campaign.PhaseFailed:
		return string(campaign.PhaseFailed)
	case campaign.PhaseGone, campaign.PhaseDestroyed:
		return string(campaign.PhaseGone)
	default:
		return string(campaign.PhaseConverging)
	}
}

// toConditions maps sysbox's own condition report into the wire shape, keeping
// the three-valued status intact. A missing topology yields an empty array,
// never null.
func toConditions(status *campaign.TopologyStatus) []condition {
	if status == nil {
		return []condition{}
	}
	out := make([]condition, 0, len(status.Conditions))
	for _, c := range status.Conditions {
		out = append(out, condition{
			Type:         string(c.Type),
			Status:       string(c.Status),
			Reason:       c.Reason,
			Message:      c.Message,
			FailedChecks: c.FailedChecks,
		})
	}
	return out
}

// toEvents maps the ledger rows into the wire timeline, preserving ascending
// order (the store already sorted them) and normalizing a nil condition slice
// to an empty array.
func toEvents(rows []assignmentquery.Event) []event {
	out := make([]event, 0, len(rows))
	for _, row := range rows {
		out = append(out, event{
			OccurredAt: row.OccurredAt,
			Actor:      row.Actor,
			FromPhase:  row.FromPhase,
			ToPhase:    row.ToPhase,
			Reason:     row.Reason,
			Message:    row.Message,
			Observed:   row.Observed,
			Conditions: toConditionsFromSlice(row.Conditions),
		})
	}
	return out
}

func toObservations(rows []assignmentquery.Observation) []observation {
	out := make([]observation, 0, len(rows))
	for _, row := range rows {
		out = append(out, observation{
			Source:      row.Source,
			ExternalRef: row.ExternalRef,
			OccurredAt:  row.OccurredAt,
			Metadata:    row.Metadata,
		})
	}
	return out
}

func toConditionsFromSlice(conditions []campaign.Condition) []condition {
	out := make([]condition, 0, len(conditions))
	for _, c := range conditions {
		out = append(out, condition{
			Type:         string(c.Type),
			Status:       string(c.Status),
			Reason:       c.Reason,
			Message:      c.Message,
			FailedChecks: c.FailedChecks,
		})
	}
	return out
}

func summarize(a campaign.Assignment, phase string, displayName string, ordinal int) assignmentSummary {
	topology, _ := a.TopologyForGeneration(a.Generation)
	return assignmentSummary{TopologyName: topology,
		Generation:         a.Generation,
		AssignmentID:       a.ID,
		TeamID:             a.TeamID,
		ScenarioRevisionID: a.ScenarioRevisionID,
		DisplayName:        displayName,
		Ordinal:            ordinal,
		ReadyDeadlineAt:    a.ReadyDeadlineAt,
		Phase:              phase,
		Outcome:            nullableOutcome(a.Outcome),
		FailureClass:       nullableString(string(a.FailureClass)),
		FailureMessage:     nullableString(a.FailureMessage),
		Active:             a.Active,
		Retired:            a.Retired,
		AdminPaused:        a.AdminPaused, AdminArchived: a.AdminArchived, SuspendPending: a.SuspendPending, CleanupState: a.CleanupState, ControlVersion: a.ControlVersion,
	}
}

func nullableOutcome(outcome *campaign.Outcome) *string {
	if outcome == nil {
		return nil
	}
	return nullableString(string(*outcome))
}

func nullableString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		// The headers are already on the wire; nothing more to do than note
		// the failure in the log.
		http.Error(w, "", http.StatusInternalServerError)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": publicErrorMessage(status, err)})
}

func (s *Server) handleListGenerations(w http.ResponseWriter, r *http.Request) {
	if s.generations == nil {
		writeError(w, 503, errors.New("generation directory unavailable"))
		return
	}
	rows, err := s.generations.List(r.Context(), r.PathValue("assignment_id"))
	if err != nil {
		writeError(w, 503, errors.New("generation directory unavailable"))
		return
	}
	writeJSON(w, 200, map[string]any{"generations": rows})
}
