package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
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
		if row.Assignment.Retired {
			continue
		}
		role := contestantSeatRole(row.Assignment, id.TeamID)
		if role == "" {
			writeError(w, http.StatusInternalServerError, errors.New("assignment has no Match contestant seat"))
			return
		}
		phase, _, err := s.observeAssignment(r.Context(), row.Assignment)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		summary := summarize(row.Assignment, phase, row.DisplayName, row.Ordinal)
		summary.MatchID = row.MatchID
		summary.RedTeamID = row.Assignment.RedTeamID
		summary.RedTeamName = row.RedTeamName
		summary.Release = row.Release
		summary.SeatRole = role
		summaries = append(summaries, summary)
	}

	writeJSON(w, http.StatusOK, contestantMe{
		CampaignID:  id.CampaignID,
		TeamID:      id.TeamID,
		Name:        name,
		Assignments: summaries,
	})
}

func contestantSeatRole(a campaign.Assignment, teamID string) string {
	if teamID != "" && teamID == a.RedTeamID {
		return "red"
	}
	if teamID != "" && teamID == a.BlueTeamID {
		return "blue"
	}
	return ""
}

// handleContestantScores matches the authenticated campaign and team identity.
func (s *Server) handleContestantScores(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		return
	}

	standings, err := s.scoreboard.Standings(r.Context(), id.CampaignID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// Missing/non-scoring seats retain an explicit identity without an invented rank.
	name := "[" + id.CampaignID + "] " + id.TeamID
	result := contestantScore{Name: name, CampaignID: id.CampaignID, TeamID: id.TeamID, Pos: 0, Score: 0}
	for _, st := range standings {
		if st.CampaignID == id.CampaignID && st.TeamID == id.TeamID {
			result = contestantScore{Name: st.TeamName, TeamName: st.TeamName, CampaignID: st.CampaignID, TeamID: st.TeamID, Pos: st.Pos, Score: st.Score}
			break
		}
	}
	writeJSON(w, http.StatusOK, result)
}

// handleContestantScoreboard returns the logged-in team's campaign leaderboard
// (every team in the campaign, not just this one), so contestants see the
// standings down to this team's campaign.
func (s *Server) handleContestantScoreboard(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		return
	}

	standings, err := s.scoreboard.Standings(r.Context(), id.CampaignID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, scoreboardList{Standings: buildScoreboardEntries(standings, id.CampaignID)})
}

// handleContestantScoreboardHistory returns the logged-in team's campaign
// score trend (per-team cumulative-score series), filtered to this campaign.
func (s *Server) handleContestantScoreboardHistory(w http.ResponseWriter, r *http.Request) {
	out, err := s.readScoreboardSnapshot(r.Context(), contestantFrom(r.Context()).CampaignID)
	if err != nil {
		writeError(w, 503, errors.New("scoreboard unavailable"))
		return
	}
	writeJSON(w, 200, scoreboardHistory{Series: out.Series})
}

// handleContestantActivate delegates the authenticated switch to its application use case.
func (s *Server) handleContestantActivate(w http.ResponseWriter, r *http.Request) {
	if s.activator == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("activation unavailable"))
		return
	}
	assignmentID := r.PathValue("assignment_id")
	if err := s.activator.Activate(r.Context(), authentication.Principal(r.Context()), assignmentID); err != nil {
		if releaseError(w, err) {
			return
		}
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, campaign.ErrNotFound):
			status = http.StatusNotFound
		case errors.Is(err, identity.ErrUnauthenticated):
			status = http.StatusUnauthorized
		case errors.Is(err, identity.ErrForbidden):
			status = http.StatusForbidden
		case errors.Is(err, activate.ErrUnavailable), errors.Is(err, activate.ErrQuarantined):
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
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
