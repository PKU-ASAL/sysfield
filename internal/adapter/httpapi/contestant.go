package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// handleContestantMe returns the logged-in team's identity plus its assignments
// with the same phase projection the operator's overview uses.
func (s *Server) handleContestantMe(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())

	name, err := s.store.TeamName(r.Context(), id.CampaignID, id.TeamID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	rows, err := s.store.ListAssignmentsForTeam(r.Context(), id.CampaignID, id.TeamID)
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
