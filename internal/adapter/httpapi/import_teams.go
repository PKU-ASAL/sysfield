package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

// teamRow is one parsed roster line: a student id plus an optional name.
type teamRow struct {
	StudentID string
	Name      string
}

// handleImportTeams bulk-adds a roster to a campaign. Each student becomes one
// team (team_id = student_id, so the team id is stable and predictable), the
// student's archive row is upserted, and campaign_teams.student_id is set as
// the whitelist's source of truth. The roster is CSV text — column 1 is the
// student id, column 2 an optional name.
func (s *Server) handleImportTeams(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	var req importTeamsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	rows, err := parseTeamCSV(req.CSV)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: import requires at least one student id"))
		return
	}

	// 先写档案（users），再建队。档案 upsert 幂等，重复导入只更新姓名。
	profiles := make([]postgres.UserProfile, 0, len(rows))
	for _, row := range rows {
		profiles = append(profiles, postgres.UserProfile{StudentID: row.StudentID, Name: row.Name})
	}
	if err := s.participants.UpsertUsers(r.Context(), profiles); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	imported := 0
	var failures []string
	tokens := map[string]string{}
	for _, row := range rows {
		_, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{
			CampaignID:      campaignID,
			TeamID:          row.StudentID,
			Name:            row.Name,
			StudentID:       row.StudentID,
			ReadyDeadlineAt: time.Now().Add(addTeamReadyTTL),
		})
		if err != nil {
			if errors.Is(err, buildcampaign.ErrTeamLimit) {
				writeError(w, http.StatusConflict, fmt.Errorf("import stopped at %d/%d: %w", imported, len(rows), err))
				return
			}
			failures = append(failures, fmt.Sprintf("%s: %v", row.StudentID, err))
			continue
		}
		if token, _, tokenErr := s.issueTeamToken(r.Context(), campaignID, row.StudentID); tokenErr != nil {
			failures = append(failures, fmt.Sprintf("%s: team token: %v", row.StudentID, tokenErr))
			continue
		} else {
			tokens[row.StudentID] = token
		}
		imported++
	}

	result := importTeamsResult{
		CampaignID: campaignID,
		Imported:   imported,
		Total:      len(rows),
		Failures:   failures,
		TeamTokens: tokens,
	}
	if len(failures) > 0 {
		writeJSON(w, http.StatusOK, result)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// parseTeamCSV parses a roster into rows. It accepts comma- or tab-separated
// text; a leading header row (e.g. "学号,姓名" or "student_id,name") is skipped,
// and blank lines are ignored.
func parseTeamCSV(text string) ([]teamRow, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil
	}

	// 无逗号但有制表符 → 按制表符分隔（从 Excel 粘贴常见）。
	comma := ','
	if !strings.Contains(text, ",") && strings.Contains(text, "\t") {
		comma = '\t'
	}

	r := csv.NewReader(strings.NewReader(text))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("httpapi: parse roster csv: %w", err)
	}

	var rows []teamRow
	for i, rec := range records {
		if len(rec) == 0 {
			continue
		}
		studentID := strings.TrimSpace(rec[0])
		if studentID == "" {
			continue
		}
		if i == 0 && isHeaderField(studentID) {
			continue
		}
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
