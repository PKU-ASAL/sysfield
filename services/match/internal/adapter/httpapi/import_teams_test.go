package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/uaaa"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type importTeamBuilder struct {
	builder
	calls    int
	limit    int
	existing bool
}

func (b *importTeamBuilder) AddTeam(_ context.Context, _ []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error) {
	b.calls++
	if b.calls == b.limit {
		return buildcampaign.AddTeamResult{}, buildcampaign.ErrTeamLimit
	}
	return buildcampaign.AddTeamResult{TeamID: "team-" + input.StudentID, Created: !b.existing}, nil
}

type importTeamEnrollment struct {
	teamJoinEnrollmentStub
	err      error
	hasToken bool
}

func (s importTeamEnrollment) IssueTeamTokenIfMissing(_ context.Context, _, _, _ string, _ time.Time) (enrollment.Enrollment, bool, error) {
	return enrollment.Enrollment{}, !s.hasToken, s.err
}

func importTeamsResponse(t *testing.T, builder *importTeamBuilder, enrollment enrollment.Store, roster ...string) (int, importTeamsResult) {
	t.Helper()
	csvText := "1001,Alice\n1002,Bob"
	if len(roster) > 0 {
		csvText = roster[0]
	}
	s := &Server{
		builder:    builder,
		campaigns:  packageCampaign{c: campaign.Campaign{State: campaign.StateCommitted, WindowCloseAt: time.Now().Add(time.Hour)}},
		enrollment: enrollment,
		oauth:      &oauthRuntime{config: uaaa.Config{Issuer: "https://issuer.test"}},
	}
	body, err := json.Marshal(importTeamsRequest{CSV: csvText})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/v1/campaigns/c1/teams/import", strings.NewReader(string(body)))
	r.SetPathValue("campaign_id", "c1")
	w := httptest.NewRecorder()
	s.handleImportTeams(w, r)
	var result importTeamsResult
	if w.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	}
	return w.Code, result
}

func TestImportTeamsReturnsCommittedProgressAtCapacity(t *testing.T) {
	status, result := importTeamsResponse(t, &importTeamBuilder{limit: 2}, importTeamEnrollment{}, "1001,Alice\n1002,Bob\n1003,Carol\n1004,Dan")
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, 1, result.Imported)
	require.Equal(t, 4, result.Total)
	require.Contains(t, result.TeamTokens, "team-1001")
	require.Len(t, result.Failures, 3)
	require.Contains(t, result.Failures[0], "队伍数量已达上限")
	require.NotContains(t, strings.Join(result.Failures, " "), "not attempted")
	for _, id := range []string{"1002", "1003", "1004"} {
		require.Contains(t, strings.Join(result.Failures, " "), id)
	}
}

func TestImportTeamsCountsRegisteredTeamWhenTokenIssuanceFails(t *testing.T) {
	status, result := importTeamsResponse(t, &importTeamBuilder{}, importTeamEnrollment{err: errors.New("token store unavailable")})
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, 2, result.Imported)
	require.Equal(t, 2, result.Total)
	require.Empty(t, result.TeamTokens)
	require.Len(t, result.Failures, 2)
	require.Contains(t, result.Failures[0], "登录凭据生成失败")
	require.NotContains(t, result.Failures[0], "token store unavailable")
}

func TestImportTeamsRetryDoesNotReissueTokens(t *testing.T) {
	status, result := importTeamsResponse(t, &importTeamBuilder{existing: true}, importTeamEnrollment{hasToken: true})
	require.Equal(t, http.StatusOK, status)
	require.Zero(t, result.Imported)
	require.Empty(t, result.TeamTokens)
	require.Empty(t, result.Failures)
}

func TestImportTeamsRetryCompletesMissingToken(t *testing.T) {
	status, result := importTeamsResponse(t, &importTeamBuilder{existing: true}, importTeamEnrollment{})
	require.Equal(t, http.StatusOK, status)
	require.Zero(t, result.Imported)
	require.Len(t, result.TeamTokens, 2)
	require.Empty(t, result.Failures)
}

func TestPreviewTeamsUsesImportCSVParser(t *testing.T) {
	s := &Server{oauth: &oauthRuntime{}}
	r := httptest.NewRequest(http.MethodPost, "/v1/campaigns/c1/teams/import/preview", strings.NewReader(`{"csv":"student_id,name\n1001,\"Ada, Lovelace\"\n1002,Bob"}`))
	w := httptest.NewRecorder()
	s.handlePreviewTeams(w, r)
	require.Equal(t, http.StatusOK, w.Code)
	var result struct {
		Rows []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"rows"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Equal(t, []string{"1001", "1002"}, []string{result.Rows[0].ID, result.Rows[1].ID})
	require.Equal(t, "Ada, Lovelace", result.Rows[0].Name)
}

func TestParseTeamCSVSkipsBOMHeaderInTabRoster(t *testing.T) {
	rows, err := parseTeamCSV("\uFEFFstudent_id\tname\n1001\tAda")
	require.NoError(t, err)
	require.Equal(t, []teamRow{{StudentID: "1001", Name: "Ada"}}, rows)
}

func TestParseTeamCSVKeepsQuotedCommaInTabRoster(t *testing.T) {
	rows, err := parseTeamCSV("student_id\tname\n1001\t\"Ada, Lovelace\"")
	require.NoError(t, err)
	require.Equal(t, []teamRow{{StudentID: "1001", Name: "Ada, Lovelace"}}, rows)
}

func TestParseTeamCSVRejectsRowsThatWouldBeSilentlyDropped(t *testing.T) {
	for _, roster := range []string{
		"1001,Alice\n,Bob\n1002,Carol",
		"1001,Alice\n1002,Bob,unexpected",
		"1001,Alice\n1001,Bob",
	} {
		_, err := parseTeamCSV(roster)
		require.ErrorContains(t, err, "第 2 行")
	}
}

func TestImportTeamsRejectsUnavailableCampaignBeforeAddingRows(t *testing.T) {
	for _, state := range campaign.AllStates() {
		t.Run(string(state), func(t *testing.T) {
			if state == campaign.StateCommitted || state == campaign.StateOpen {
				return
			}
			assertImportRejected(t, campaign.Campaign{State: state, WindowCloseAt: time.Now().Add(time.Hour)})
		})
	}
	for _, state := range []campaign.State{campaign.StateCommitted, campaign.StateOpen} {
		t.Run(string(state)+" expired", func(t *testing.T) {
			assertImportRejected(t, campaign.Campaign{State: state, WindowCloseAt: time.Now().Add(-time.Hour)})
		})
	}
}

func assertImportRejected(t *testing.T, c campaign.Campaign) {
	t.Helper()
	b := &importTeamBuilder{}
	s := &Server{builder: b, campaigns: packageCampaign{c: c}, enrollment: importTeamEnrollment{}, oauth: &oauthRuntime{config: uaaa.Config{Issuer: "https://issuer.test"}}}
	r := httptest.NewRequest(http.MethodPost, "/v1/campaigns/c1/teams/import", strings.NewReader(`{"csv":"1001,Alice\n1002,Bob"}`))
	r.SetPathValue("campaign_id", "c1")
	w := httptest.NewRecorder()
	s.handleImportTeams(w, r)
	require.Equal(t, http.StatusConflict, w.Code)
	require.Zero(t, b.calls)
	require.Contains(t, w.Body.String(), "比赛当前不接受报名")
	require.NotContains(t, w.Body.String(), "1001")
	require.NotContains(t, w.Body.String(), "failures")
}
