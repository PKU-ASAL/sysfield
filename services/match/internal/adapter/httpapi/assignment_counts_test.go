package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type assignmentCountReader struct {
	assignmentquery.Reader
	rows []assignmentquery.Assignment
}

func (s assignmentCountReader) ListAssignments(context.Context, string) ([]assignmentquery.Assignment, error) {
	return s.rows, nil
}

func (s assignmentCountReader) ListAssignmentsForTeam(context.Context, string, string) ([]assignmentquery.Assignment, error) {
	return s.rows, nil
}

func TestAssignmentCountsExcludeRetiredAndInactiveHistory(t *testing.T) {
	for _, phase := range []campaign.Phase{campaign.PhaseReady, campaign.PhaseFailed} {
		for _, team := range []bool{false, true} {
			t.Run(string(phase)+map[bool]string{false: "/campaign", true: "/team"}[team], func(t *testing.T) {
				outcome := campaign.OutcomeReady
				rows := make([]assignmentquery.Assignment, 4)
				for i, id := range []string{"current", "retired", "inactive", "retired-stale-active"} {
					rows[i].Assignment = campaign.Assignment{ID: id, CampaignID: "c", TeamID: "t", ScenarioRevisionID: "rev", Active: i != 2, Retired: i == 1 || i == 3, Outcome: &outcome}
				}
				s := &Server{assignments: assignmentCountReader{rows: rows}, observer: inventoryObserver{status: &campaign.TopologyStatus{Phase: phase}}}
				req := httptest.NewRequest(http.MethodGet, "/", nil)
				req.SetPathValue("campaign_id", "c")
				req.SetPathValue("team_id", "t")
				w := httptest.NewRecorder()
				if team {
					s.handleListAssignmentsForTeam(w, req)
				} else {
					s.handleListAssignments(w, req)
				}
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				var body assignmentList
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
				require.Len(t, body.Assignments, len(rows), "history remains in the response")
				if phase == campaign.PhaseReady {
					require.Equal(t, 1, body.ReadyCount)
					require.Zero(t, body.FailedCount)
				} else {
					require.Zero(t, body.ReadyCount)
					require.Equal(t, 1, body.FailedCount)
				}
			})
		}
	}
}
