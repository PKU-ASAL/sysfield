package httpapi

import (
	"errors"
	"net/http"
)

type matchSeatResult struct {
	ID     string `json:"id"`
	TeamID string `json:"team_id"`
	Role   string `json:"role"`
}
type matchResult struct {
	ID           string            `json:"id"`
	CampaignID   string            `json:"campaign_id"`
	AssignmentID string            `json:"assignment_id"`
	Finalized    bool              `json:"finalized"`
	Seats        []matchSeatResult `json:"seats"`
}

func (s *Server) handleListMatches(w http.ResponseWriter, r *http.Request) {
	if s.matches == nil {
		writeError(w, 503, errors.New("match reader unavailable"))
		return
	}
	rows, err := s.matches.ListMatches(r.Context(), r.PathValue("campaign_id"))
	if err != nil {
		writeError(w, 503, errors.New("match inventory unavailable"))
		return
	}
	out := make([]matchResult, 0, len(rows))
	for _, m := range rows {
		item := matchResult{ID: m.ID, CampaignID: m.CampaignID, AssignmentID: m.AssignmentID, Finalized: m.Finalized, Seats: make([]matchSeatResult, 0, len(m.Seats))}
		for _, seat := range m.Seats {
			item.Seats = append(item.Seats, matchSeatResult{ID: seat.ID, TeamID: seat.TeamID, Role: string(seat.Role)})
		}
		out = append(out, item)
	}
	writeJSON(w, 200, map[string]any{"matches": out})
}
