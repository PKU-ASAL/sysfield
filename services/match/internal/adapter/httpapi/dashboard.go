package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// handleScoreboard reads standings in the requested campaign scope.
func (s *Server) handleScoreboard(w http.ResponseWriter, r *http.Request) {
	if s.scoreboard == nil {
		return
	}

	standings, err := s.scoreboard.Standings(r.Context(), r.URL.Query().Get("campaign_id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	filter := r.URL.Query().Get("campaign_id")
	if isE2EOperator(authentication.Principal(r.Context())) && !strings.HasPrefix(filter, "e2e-") {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	writeJSON(w, http.StatusOK, scoreboardList{Standings: buildScoreboardEntries(standings, filter)})
}

// Explicit campaign identities scope the response.
// A non-empty campaignFilter keeps only that campaign's rows (the contestant
// scoreboard uses this to hide other campaigns).
func buildScoreboardEntries(standings []dashboards.Standing, campaignFilter string) []scoreboardEntry {
	out := make([]scoreboardEntry, 0, len(standings))
	for _, st := range standings {
		cid := st.CampaignID
		if campaignFilter != "" && cid != campaignFilter {
			continue
		}
		members := make([]scoreboardMember, 0, len(st.Members))
		for _, m := range st.Members {
			members = append(members, scoreboardMember{Name: m.Name, Score: m.Score})
		}
		out = append(out, scoreboardEntry{
			Pos:        st.Pos,
			ReachedAt:  st.ReachedAt,
			Name:       st.TeamName,
			TeamID:     st.TeamID,
			TeamName:   st.TeamName,
			CampaignID: cid,
			Score:      st.Score,
			Members:    members,
		})
	}
	if campaignFilter != "" {
		sort.SliceStable(out, func(i, j int) bool {
			a, b := out[i], out[j]
			if a.Score != b.Score {
				return a.Score > b.Score
			}
			if a.ReachedAt == nil && b.ReachedAt != nil {
				return false
			}
			if a.ReachedAt != nil && b.ReachedAt == nil {
				return true
			}
			if a.ReachedAt != nil && !a.ReachedAt.Equal(*b.ReachedAt) {
				return a.ReachedAt.Before(*b.ReachedAt)
			}
			return a.TeamID < b.TeamID
		})
		for i := range out {
			out[i].Pos = i + 1
			if i > 0 && out[i].Score == out[i-1].Score &&
				((out[i].ReachedAt == nil && out[i-1].ReachedAt == nil) ||
					(out[i].ReachedAt != nil && out[i-1].ReachedAt != nil && out[i].ReachedAt.Equal(*out[i-1].ReachedAt))) {
				out[i].Pos = out[i-1].Pos
			}
		}
	}
	return out
}

// Legacy history endpoint projects the same batch snapshot as the combined endpoint.
func (s *Server) handleScoreboardHistory(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("campaign_id")
	if isE2EOperator(authentication.Principal(r.Context())) && !strings.HasPrefix(filter, "e2e-") {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	out, err := s.readScoreboardSnapshot(r.Context(), filter)
	if err != nil {
		writeError(w, 503, errors.New("scoreboard unavailable"))
		return
	}
	writeJSON(w, 200, scoreboardHistory{Series: out.Series})
}

type scoreboardSnapshot struct {
	CampaignID string            `json:"campaign_id"`
	SnapshotAt time.Time         `json:"snapshot_at"`
	Standings  []scoreboardEntry `json:"standings"`
	Series     []scoreSeries     `json:"series"`
}

func (s *Server) readScoreboardSnapshot(ctx context.Context, filter string) (scoreboardSnapshot, error) {
	out := scoreboardSnapshot{CampaignID: filter, Standings: []scoreboardEntry{}, Series: []scoreSeries{}}
	if s.scoreboard == nil {
		return out, errors.New("scoreboard unavailable")
	}
	snapshot, err := s.scoreboard.Snapshot(ctx, filter)
	if err != nil {
		return out, err
	}
	out.SnapshotAt = snapshot.At
	rows := []dashboards.Standing{}
	for _, team := range snapshot.Teams {
		if filter != "" && team.Standing.CampaignID != filter {
			continue
		}
		rows = append(rows, team.Standing)
		out.Series = append(out.Series, buildScoreSeries(team.Standing, team.Solves))
	}
	out.Standings = buildScoreboardEntries(rows, filter)
	return out, nil
}
func (s *Server) handleScoreboardSnapshot(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("campaign_id")
	if isE2EOperator(authentication.Principal(r.Context())) && !strings.HasPrefix(filter, "e2e-") {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	s.serveScoreboardSnapshot(w, r, filter)
}
func (s *Server) handleContestantScoreboardSnapshot(w http.ResponseWriter, r *http.Request) {
	s.serveScoreboardSnapshot(w, r, contestantFrom(r.Context()).CampaignID)
}
func (s *Server) serveScoreboardSnapshot(w http.ResponseWriter, r *http.Request, filter string) {
	out, err := s.readScoreboardSnapshot(r.Context(), filter)
	if err != nil {
		writeError(w, 503, errors.New("scoreboard unavailable"))
		return
	}
	writeJSON(w, 200, out)
}

// buildScoreSeries accumulates one team's solves into a cumulative score line,
// oldest solve first. A team with no solves yields an empty points slice.
func buildScoreSeries(st dashboards.Standing, solves []dashboards.Solve) scoreSeries {
	sort.SliceStable(solves, func(i, j int) bool { return solves[i].Date.Before(solves[j].Date) })
	total := 0
	points := make([]scorePoint, 0, len(solves))
	for _, solve := range solves {
		total += solve.Value
		points = append(points, scorePoint{T: solve.Date.Unix(), Score: total})
	}
	return scoreSeries{
		Name:       st.TeamName,
		TeamID:     st.TeamID,
		TeamName:   st.TeamName,
		CampaignID: st.CampaignID,
		Points:     points,
	}
}

// handleSla serves one campaign's service reachability as uptime bars. It is
// per-campaign by design: an environment's services are meaningless without the
// campaign that owns them, and the topology→team parse below needs the campaign
// prefix. window and step are Prometheus-style duration strings (default 1h and
// 30s, the blackbox scrape interval).
func (s *Server) handleSla(w http.ResponseWriter, r *http.Request) {
	if s.sla == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: SLA dashboard not configured (missing Prometheus source)"))
		return
	}

	campaignID := r.URL.Query().Get("campaign_id")
	if campaignID == "" {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: sla requires campaign_id"))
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

	series, err := s.sla.ProbeSeries(r.Context(), campaignID, start, end, step)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusOK, buildSlaResult(campaignID, window, series, step))
}

// buildSlaResult groups probe series by topology into environments, then per
// environment lists each service with its uptime and merged segments. Output is
// sorted (environment by topology, service by name) so the response is stable.
func buildSlaResult(campaignID string, window time.Duration, series []dashboards.ProbeSeries, step time.Duration) slaResult {
	byTopology := make(map[string]*slaEnvironment, len(series))
	for _, s := range series {
		env, ok := byTopology[s.Topology]
		if !ok {
			teamID, _ := parseTeamFromTopology(s.Topology, campaignID)
			env = &slaEnvironment{Topology: s.Topology, TeamID: teamID}
			byTopology[s.Topology] = env
		}
		svc := buildSlaService(s.Samples, step)
		svc.Service = s.Service
		svc.Node = s.Node
		env.Services = append(env.Services, svc)
	}

	topologies := make([]string, 0, len(byTopology))
	for topo := range byTopology {
		topologies = append(topologies, topo)
	}
	sort.Strings(topologies)

	result := slaResult{
		CampaignID:    campaignID,
		WindowSeconds: int64(window.Seconds()),
		Environments:  make([]slaEnvironment, 0, len(topologies)),
	}
	for _, topo := range topologies {
		env := byTopology[topo]
		sort.Slice(env.Services, func(i, j int) bool { return env.Services[i].Service < env.Services[j].Service })
		result.Environments = append(result.Environments, *env)
	}
	return result
}

// buildSlaService collapses one service's sample stream into an uptime fraction
// and a list of merged up/down segments. An empty stream yields zero segments
// (the frontend renders "no data"), and uptime is up-samples / total-samples.
func buildSlaService(samples []dashboards.Sample, step time.Duration) slaService {
	svc := slaService{Segments: []slaSegment{}, Checks: make([]slaCheck, 0, len(samples))}
	if len(samples) == 0 {
		return svc
	}

	upCount := 0
	var responseTotal float64
	responseCount := 0
	var current *slaSegment
	for _, sample := range samples {
		status := "down"
		if sample.Up {
			status = "up"
		}
		svc.Checks = append(svc.Checks, slaCheck{Timestamp: sample.T, Status: status, ResponseMS: sample.ResponseMS})
		if sample.Up {
			upCount++
			if sample.ResponseMS != nil {
				responseTotal += *sample.ResponseMS
				responseCount++
			}
		}
		if current == nil || current.Up != sample.Up {
			svc.Segments = append(svc.Segments, slaSegment{Up: sample.Up})
			current = &svc.Segments[len(svc.Segments)-1]
		}
		current.DurationSeconds += step.Seconds()
	}
	if responseCount > 0 {
		average := responseTotal / float64(responseCount)
		svc.AverageResponseMS = &average
	}
	svc.Uptime = float64(upCount) / float64(len(samples))
	return svc
}

// parseTeamFromTopology extracts the team id from a topology name given the
// owning campaign. Topology names are cf-<campaign>-<team>-<8hex>-g<generation>
// (campaign.DeriveTopologyName); with the campaign prefix known, the team is
// everything before the trailing -<8hex>-g<generation> suffix.
func parseTeamFromTopology(topology, campaignID string) (string, bool) {
	if campaignID == "" {
		return "", false
	}
	prefix := campaign.TopologyNamePrefix + campaignID + "-"
	if !strings.HasPrefix(topology, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(topology, prefix)

	g := strings.LastIndex(rest, "-g")
	if g < 0 {
		return "", false
	}
	body := rest[:g]

	dash := strings.LastIndex(body, "-")
	if dash < 0 {
		return "", false
	}
	if len(body)-dash-1 != 8 {
		return "", false
	}
	return body[:dash], true
}

// parseDurationParam returns a Prometheus-style duration, falling back to def
// when the query parameter is absent, and rejecting empty/zero/negative values.
func parseDurationParam(raw string, def time.Duration) (time.Duration, error) {
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("httpapi: invalid duration %q", raw)
	}
	if d <= 0 {
		return 0, fmt.Errorf("httpapi: duration must be positive, got %q", raw)
	}
	return d, nil
}
