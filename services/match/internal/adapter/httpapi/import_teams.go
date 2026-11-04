package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// teamRow is one parsed roster line: a student id plus an optional name.
type teamRow struct {
	StudentID string
	Name      string
}

const maxRosterBodyBytes = 2 << 20

func (s *Server) handlePreviewTeams(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusConflict, userError("名单导入仅适用于统一认证账号"))
		return
	}
	var req importTeamsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRosterBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	rows, err := parseTeamCSV(req.CSV)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, userError("请至少填写一个学号"))
		return
	}
	preview := make([]previewTeamRow, 0, len(rows))
	for _, row := range rows {
		preview = append(preview, previewTeamRow{ID: row.StudentID, Name: row.Name})
	}
	writeJSON(w, http.StatusOK, previewTeamsResult{Rows: preview})
}

// handleImportTeams bulk-adds a roster to a campaign. Each student becomes one
// team (team_id = student_id, so the team id is stable and predictable), and
// stores a pending verified OIDC identifier without creating a user. The roster is CSV text — column 1 is the
// student id, column 2 an optional name.
func (s *Server) handleImportTeams(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusConflict, userError("名单导入仅适用于统一认证账号"))
		return
	}
	campaignID := r.PathValue("campaign_id")

	var req importTeamsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRosterBodyBytes)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	rows, err := parseTeamCSV(req.CSV)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, userError("请至少填写一个学号"))
		return
	}

	detail, err := s.campaigns.GetCampaignDetail(r.Context(), campaignID)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, query.ErrNotFound) || errors.Is(err, campaign.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	if !detail.Campaign.AcceptsEnrollment(time.Now()) {
		writeError(w, http.StatusConflict, userError("比赛当前不接受报名"))
		return
	}

	imported := 0
	var failures []string
	tokens := map[string]string{}
	for i, row := range rows {
		added, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{
			CampaignID:      campaignID,
			Name:            row.Name,
			StudentID:       row.StudentID,
			Issuer:          s.oauth.config.Issuer,
			ReadyDeadlineAt: time.Now().Add(addTeamReadyTTL),
		})
		if err != nil {
			if errors.Is(err, buildcampaign.ErrTeamLimit) {
				if imported == 0 && len(failures) == 0 {
					writeError(w, http.StatusConflict, err)
					return
				}
				failures = append(failures, fmt.Sprintf("%s：%s", row.StudentID, publicErrorMessage(500, err)))
				for _, skipped := range rows[i+1:] {
					failures = append(failures, fmt.Sprintf("%s：队伍数量已达上限，本行未导入", skipped.StudentID))
				}
				break
			}
			failures = append(failures, fmt.Sprintf("%s：%s", row.StudentID, publicErrorMessage(500, err)))
			continue
		}
		if added.Created {
			imported++
		}
		if token, tokenErr := s.issueTeamTokenIfMissing(r.Context(), campaignID, added.TeamID); tokenErr != nil {
			failures = append(failures, fmt.Sprintf("%s：队伍已创建，登录凭据生成失败", row.StudentID))
			continue
		} else if token != "" {
			tokens[added.TeamID] = token
		}
	}

	result := importTeamsResult{
		CampaignID: campaignID,
		Imported:   imported,
		Total:      len(rows),
		Failures:   failures,
		TeamTokens: tokens,
	}
	writeJSON(w, http.StatusOK, result)
}

// parseTeamCSV parses a roster into rows. It accepts comma- or tab-separated
// text; a leading header row (e.g. "学号,姓名" or "student_id,name") is skipped,
// and blank lines are ignored.
func parseTeamCSV(text string) ([]teamRow, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\uFEFF"))
	if text == "" {
		return nil, nil
	}

	read := func(delimiter rune) ([][]string, error) {
		r := csv.NewReader(strings.NewReader(text))
		r.Comma = delimiter
		r.FieldsPerRecord = -1
		r.TrimLeadingSpace = true
		return r.ReadAll()
	}
	records, err := read(',')
	if strings.Contains(text, "\t") {
		tabRecords, tabErr := read('\t')
		if tabErr == nil && len(tabRecords) > 0 && len(tabRecords[0]) >= 2 &&
			(err != nil || len(records) == 0 || len(tabRecords[0]) > len(records[0])) {
			records, err = tabRecords, nil
		}
	}
	if err != nil {
		return nil, userError("名单格式有误")
	}

	var rows []teamRow
	seen := map[string]bool{}
	for i, rec := range records {
		if len(rec) == 0 {
			continue
		}
		studentID := strings.TrimSpace(rec[0])
		if studentID == "" {
			return nil, userError(fmt.Sprintf("第 %d 行：缺少学号", i+1))
		}
		if len(rec) > 2 {
			return nil, userError(fmt.Sprintf("第 %d 行：只能填写学号和姓名两列", i+1))
		}
		if i == 0 && isHeaderField(studentID) {
			continue
		}
		if seen[studentID] {
			return nil, userError(fmt.Sprintf("第 %d 行：学号重复", i+1))
		}
		seen[studentID] = true
		name := ""
		if len(rec) > 1 {
			name = strings.TrimSpace(rec[1])
		}
		rows = append(rows, teamRow{StudentID: studentID, Name: name})
	}
	return rows, nil
}

// isHeaderField reports whether a first-column value is a header label rather
// than a student id.
func isHeaderField(s string) bool {
	switch strings.ToLower(s) {
	case "student_id", "studentid", "student id", "id", "stuid", "学号", "学号/姓名", "学号,姓名":
		return true
	}
	return false
}
