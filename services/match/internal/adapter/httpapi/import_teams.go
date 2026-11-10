package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type teamRow struct {
	Email string
	Name  string
}

const maxRosterBodyBytes = 2 << 20

func parseTeamCSV(text string) ([]teamRow, error) {
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	reader.FieldsPerRecord = -1
	rows := []teamRow{}
	seen := map[string]bool{}
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("CSV 格式无效")
		}
		if len(record) != 2 {
			return nil, errors.New("每行必须为队名,邮箱")
		}
		name, email := strings.TrimSpace(record[0]), strings.TrimSpace(record[1])
		if len(rows) == 0 && (name == "name" || name == "队名") {
			continue
		}
		if name == "" || seen[name] {
			return nil, errors.New("队名为空或重复")
		}
		seen[name] = true
		rows = append(rows, teamRow{Name: name, Email: email})
		if len(rows) > 1000 {
			return nil, errors.New("每次最多导入 1000 行")
		}
	}
	if len(rows) == 0 {
		return nil, errors.New("名单为空")
	}
	return rows, nil
}
func (s *Server) handlePreviewTeams(w http.ResponseWriter, r *http.Request) {
	var req importTeamsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRosterBodyBytes)).Decode(&req); err != nil {
		writeError(w, 400, err)
		return
	}
	rows, err := parseTeamCSV(req.CSV)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	preview := []previewTeamRow{}
	for _, row := range rows {
		preview = append(preview, previewTeamRow{Email: row.Email, Name: row.Name})
	}
	writeJSON(w, 200, previewTeamsResult{Rows: preview})
}
func (s *Server) handleImportTeams(w http.ResponseWriter, r *http.Request) {
	if s.invitations == nil {
		writeError(w, 503, errors.New("invitation service unavailable"))
		return
	}
	var req importTeamsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRosterBodyBytes)).Decode(&req); err != nil {
		writeError(w, 400, err)
		return
	}
	if len(req.IdempotencyKey) < 8 || len(req.IdempotencyKey) > 100 {
		writeError(w, 400, errors.New("导入请求标识无效"))
		return
	}
	rows, err := parseTeamCSV(req.CSV)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	out := importTeamsResult{CampaignID: r.PathValue("campaign_id"), Total: len(rows), Invitations: map[string]string{}}
	for i, row := range rows {
		result, err := s.invitations.Create(r.Context(), out.CampaignID, row.Name, row.Email, fmt.Sprintf("%s:%d", req.IdempotencyKey, i))
		if err != nil {
			out.Failures = append(out.Failures, fmt.Sprintf("第 %d 行：%s", i+1, publicErrorMessage(409, err)))
			continue
		}
		if result.Created {
			out.Imported++
		}
		if result.Invitation != "" {
			out.Invitations[result.TeamID] = result.Invitation
		}
	}
	writeJSON(w, 200, out)
}
