package httpapi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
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

// handleContestantScores returns the logged-in team's scoreboard row, matched by
// the "[campaign_id] team_id" display-name convention. A team with no solves yet
// yields a zero score.
func (s *Server) handleContestantScores(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	if s.scoreboard == nil {
		return
	}

	standings, err := s.scoreboard.Standings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	// 内部计分账本没有成员级分数：队伍即账号，按约定展示名精确匹配。
	name := "[" + id.CampaignID + "] " + id.TeamID
	result := contestantScore{Name: name, Pos: 0, Score: 0}
	for _, st := range standings {
		if st.Name == name {
			result = contestantScore{Name: st.Name, Pos: st.Pos, Score: st.Score}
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

// handleContestantActivate delegates the authenticated switch to its application use case.
func (s *Server) handleContestantActivate(w http.ResponseWriter, r *http.Request) {
	if s.activator == nil {
		writeError(w, http.StatusServiceUnavailable, userError("切换赛题服务暂不可用，请稍后重试"))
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
			err = userError("赛题环境不存在或已不可用，请刷新赛题列表")
		case errors.Is(err, identity.ErrUnauthenticated):
			status = http.StatusUnauthorized
		case errors.Is(err, identity.ErrForbidden):
			status = http.StatusForbidden
		case errors.Is(err, activate.ErrUnavailable):
			status = http.StatusConflict
		case errors.Is(err, context.DeadlineExceeded):
			status = http.StatusServiceUnavailable
			log.Printf("activate assignment=%s timed out: %v", assignmentID, err)
			err = userError("切换赛题请求超时，请刷新环境状态后重试")
		case errors.Is(err, context.Canceled):
			status = http.StatusServiceUnavailable
			err = userError("切换赛题请求已中断，请刷新环境状态后重试")
		default:
			log.Printf("activate assignment=%s failed: %v", assignmentID, err)
			err = userError("切换赛题服务异常，请刷新环境状态后重试；若持续失败请联系管理员")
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
