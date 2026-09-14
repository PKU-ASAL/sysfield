package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// handleContestantMe returns the logged-in team's identity plus its assignments
// with the same phase projection the operator's overview uses.
func (s *Server) handleContestantMe(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())

	name, err := s.participants.TeamName(r.Context(), id.CampaignID, id.TeamID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	rows, err := s.assignments.ListAssignmentsForTeam(r.Context(), id.CampaignID, id.TeamID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	summaries := make([]assignmentSummary, 0, len(rows))
	for _, row := range rows {
		phase, _, err := s.observeAssignment(r.Context(), row.Assignment)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		summaries = append(summaries, summarize(row.Assignment, phase))
	}

	writeJSON(w, http.StatusOK, contestantMe{
		CampaignID:  id.CampaignID,
		TeamID:      id.TeamID,
		Name:        name,
		Assignments: summaries,
	})
}

// handleContestantScores returns the logged-in team's scoreboard row, matched by
// its captain username (campaign_id-team_id) inside the CTFd standings' members.
// A team with no solves yet yields a zero score.
func (s *Server) handleContestantScores(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: scoreboard not configured (missing CTFd source)"))
		return
	}

	standings, err := s.scoreboard.Standings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	username := id.CampaignID + "-" + id.TeamID
	result := contestantScore{Name: username, Pos: 0, Score: 0}
	for _, st := range standings {
		for _, m := range st.Members {
			if m.Name == username {
				result = contestantScore{Name: st.Name, Pos: st.Pos, Score: st.Score}
				break
			}
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// handleContestantScoreboard returns the logged-in team's campaign leaderboard
// (every team in the campaign, not just this one), so contestants see the
// standings without an admin endpoint. It filters the cross-campaign CTFd
// standings down to this team's campaign.
func (s *Server) handleContestantScoreboard(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: scoreboard not configured (missing CTFd source)"))
		return
	}

	standings, err := s.scoreboard.Standings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, scoreboardList{Standings: buildScoreboardEntries(standings, id.CampaignID)})
}

// handleContestantScoreboardHistory returns the logged-in team's campaign
// score trend (per-team cumulative-score series), filtered to this campaign.
func (s *Server) handleContestantScoreboardHistory(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: scoreboard not configured (missing CTFd source)"))
		return
	}

	standings, err := s.scoreboard.Standings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	series, err := s.buildScoreboardHistory(r.Context(), standings, id.CampaignID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, scoreboardHistory{Series: series})
}

// handleContestantActivate switches the team's active problem to the given
// assignment: it marks the target active, suspends the team's other
// assignments, and revokes their access so an old wg profile dies the moment
// the team switches. Revocation is best-effort — a down data plane is already
// not routing anyone, and reconcile's suspend-destroy releases the environment.
func (s *Server) handleContestantActivate(w http.ResponseWriter, r *http.Request) {
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	id := contestantFrom(r.Context())
	assignmentID := r.PathValue("assignment_id")

	row, err := s.assignments.GetAssignment(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if row.Assignment.TeamID != id.TeamID || row.Assignment.CampaignID != id.CampaignID {
		writeError(w, http.StatusForbidden, errors.New("httpapi: assignment does not belong to this team"))
		return
	}

	suspended, err := s.assignments.ActivateAssignment(r.Context(), id.CampaignID, id.TeamID, assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	if s.access != nil {
		for _, oldID := range suspended {
			_ = s.access.RevokeAccess(r.Context(), oldID) // best-effort; see doc comment
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{"activated": assignmentID})
}

// handleContestantSla returns the logged-in team's environments' reachability,
// filtered from the campaign's probe series down to this team's topologies.
func (s *Server) handleContestantSla(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.sla == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: SLA not configured (missing Prometheus source)"))
		return
	}

	window, err := parseDurationParam(r.URL.Query().Get("window"), time.Hour)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	step, err := parseDurationParam(r.URL.Query().Get("step"), 30*time.Second)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	end := time.Now()
	start := end.Add(-window)

	series, err := s.sla.ProbeSeries(r.Context(), id.CampaignID, start, end, step)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	prefix := campaign.TopologyNamePrefix + id.CampaignID + "-" + id.TeamID + "-"
	filtered := make([]dashboards.ProbeSeries, 0, len(series))
	for _, p := range series {
		if strings.HasPrefix(p.Topology, prefix) {
			filtered = append(filtered, p)
		}
	}

	writeJSON(w, http.StatusOK, buildSlaResult(id.CampaignID, window, filtered, step))
}
