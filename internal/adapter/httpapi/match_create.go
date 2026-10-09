package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"net/http"
	"time"
)

func (s *Server) handleCreateMatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RevisionID      string    `json:"revision_id"`
		RedTeamID       string    `json:"red_team_id"`
		BlueTeamID      string    `json:"blue_team_id"`
		ReadyDeadlineAt time.Time `json:"ready_deadline_at"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) != nil || in.RevisionID == "" || in.RedTeamID == "" {
		writeError(w, 400, errors.New("revision_id and red_team_id are required"))
		return
	}
	res, err := s.builder.CreateMatch(r.Context(), s.masterKey, buildcampaign.MatchInput{CampaignID: r.PathValue("campaign_id"), RevisionID: in.RevisionID, RedTeamID: in.RedTeamID, BlueTeamID: in.BlueTeamID, ReadyDeadlineAt: in.ReadyDeadlineAt})
	if err != nil {
		if errors.Is(err, buildcampaign.ErrInvalidCampaign) {
			writeError(w, 400, err)
		} else {
			writeError(w, 409, err)
		}
		return
	}
	writeJSON(w, 201, map[string]string{"match_id": res.MatchID, "assignment_id": res.AssignmentID})
}
