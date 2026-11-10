package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"net/http"
)

func (s *Server) handleTeamName(w http.ResponseWriter, r *http.Request) {
	if s.teamNames == nil {
		writeError(w, 503, errors.New("team naming unavailable"))
		return
	}
	var request struct {
		Name         string `json:"name"`
		ExpectedName string `json:"expected_name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&request); err != nil {
		writeError(w, 400, err)
		return
	}
	err := s.teamNames.Rename(r.Context(), enrollment.NameChange{CampaignID: r.PathValue("campaign_id"), TeamID: r.PathValue("team_id"), Name: request.Name, ExpectedName: request.ExpectedName, ActorID: authentication.Principal(r.Context()).SubjectID})
	if err != nil {
		writeError(w, 409, userError("队名修改失败，请检查比赛状态或刷新后重试"))
		return
	}
	w.WriteHeader(204)
}
