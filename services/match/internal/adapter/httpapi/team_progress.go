package httpapi

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (s *Server) handleTeamProgress(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.teamProgress == nil {
		writeError(w, 503, errors.New("progress unavailable"))
		return
	}
	limit := 25
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 50 {
			writeError(w, 400, errors.New("invalid limit"))
			return
		}
	}
	after, search := r.URL.Query().Get("after"), r.URL.Query().Get("search")
	if len(after) > 128 || len(search) > 128 {
		writeError(w, 400, errors.New("invalid filter"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	page, err := s.teamProgress.ProgressTeams(ctx, r.PathValue("campaign_id"), after, search, limit)
	if err != nil {
		writeError(w, 503, errors.New("progress unavailable"))
		return
	}
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="team-progress-page.csv"`)
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"schema_version", "snapshot_at", "campaign_id", "team_id", "team_name", "match_id", "role", "assignment_id", "scenario_revision_id", "generation", "solved", "total", "foreign_submissions"})
		safe := func(value string) string {
			if len(value) > 0 && (strings.ContainsRune("=+-@", rune(value[0])) || value[0] < 32) {
				return "'" + value
			}
			return value
		}
		for _, team := range page.Teams {
			if len(team.Matches) == 0 {
				record := make([]string, 13)
				copy(record, []string{"1", page.SnapshotAt.Format(time.RFC3339Nano), safe(r.PathValue("campaign_id")), safe(team.ID), safe(team.Name)})
				if err = writer.Write(record); err != nil {
					return
				}
			}

			for _, m := range team.Matches {
				for _, lane := range m.Lanes {
					record := []string{"1", page.SnapshotAt.Format(time.RFC3339Nano), r.PathValue("campaign_id"), team.ID, team.Name, m.ID, m.Role, lane.AssignmentID, lane.RevisionID, fmt.Sprint(lane.Generation), fmt.Sprint(lane.Solved), fmt.Sprint(lane.Total), fmt.Sprint(lane.ForeignSubmissions)}
					for i := range record {
						record[i] = safe(record[i])
					}
					if err = writer.Write(record); err != nil {
						return
					}
				}
			}
		}
		writer.Flush()
		return
	}
	writeJSON(w, 200, page)
}
