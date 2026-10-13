package httpapi

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

// teamRow is one parsed roster line: a student id plus an optional name.
type teamRow struct {
	StudentID string
	Name      string
}

const maxRosterBodyBytes = 2 << 20

func (s *Server) handlePreviewTeams(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusConflict, errors.New("student roster import requires OIDC authentication"))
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
		writeError(w, http.StatusBadRequest, errors.New("httpapi: import requires at least one student id"))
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
		writeError(w, http.StatusConflict, errors.New("student roster import requires OIDC authentication"))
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
		writeError(w, http.StatusBadRequest, errors.New("httpapi: import requires at least one student id"))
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
				failures = append(failures, fmt.Sprintf("%s: %v", row.StudentID, err))
				for _, skipped := range rows[i+1:] {
					failures = append(failures, fmt.Sprintf("%s: not attempted after team limit", skipped.StudentID))
				}
				break
			}
			failures = append(failures, fmt.Sprintf("%s: %v", row.StudentID, err))
			continue
		}
		if added.Created {
			imported++
		}
		if token, tokenErr := s.issueTeamTokenIfMissing(r.Context(), campaignID, added.TeamID); tokenErr != nil {
			failures = append(failures, fmt.Sprintf("%s: team %s registered, token unavailable: %v", row.StudentID, added.TeamID, tokenErr))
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
		return nil, fmt.Errorf("httpapi: parse roster csv: %w", err)
	}

	var rows []teamRow
	seen := map[string]bool{}
	for i, rec := range records {
		if len(rec) == 0 {
			continue
		}
		studentID := strings.TrimSpace(rec[0])
		if studentID == "" {
			return nil, fmt.Errorf("httpapi: roster row %d: student id required", i+1)
		}
		if len(rec) > 2 {
			return nil, fmt.Errorf("httpapi: roster row %d: at most two columns allowed", i+1)
		}
		if i == 0 && isHeaderField(studentID) {
			continue
		}
		if seen[studentID] {
			return nil, fmt.Errorf("httpapi: roster row %d: duplicate student id", i+1)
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
