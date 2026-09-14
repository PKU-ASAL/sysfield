package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// TestGetScenarioReturnsDetail pins the scenario detail query: metadata plus the
// declared flag list, so a scoring platform can build one challenge per flag
// without reading YAML off disk.
func TestGetScenarioReturnsDetail(t *testing.T) {
	reader := &fakeScenarioReader{
		rev: scenario.Revision{
			RevisionID: "sha256:abc",
			Metadata: map[string]string{
				"name":        "Struts2 RCE",
				"difficulty":  "L1",
				"description": "web RCE 入口",
				"task_low":    "低提示",
				"task_mid":    "中提示",
				"task_high":   "高提示",
			},
		},
		flags: []campaign.FlagSpec{
			{Name: "flag", Node: "web", Value: 100},
		},
	}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: reader, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios/sha256:abc", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scenarioDetail
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "sha256:abc", body.RevisionID)
	require.Equal(t, "Struts2 RCE", body.Name)
	require.Equal(t, "L1", body.Difficulty)
	require.Equal(t, "高提示", body.TaskHigh)
	require.Len(t, body.Flags, 1)
	require.Equal(t, "flag", body.Flags[0].Name)
	require.Equal(t, 100, body.Flags[0].Value)
}

// TestGetScenarioNotFound pins the 404 when the revision id is unknown.
func TestGetScenarioNotFound(t *testing.T) {
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: &fakeScenarioReader{}, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios/sha256:missing", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestGetCampaignReturnsDetail pins the campaign detail query: the row plus its
// frozen team and scenario rosters.
func TestGetCampaignReturnsDetail(t *testing.T) {
	store := &fakeStore{campaignDetail: postgres.CampaignDetailRow{
		Campaign: campaign.Campaign{
			ID: "camp1", Name: "L1 联测", State: campaign.StateOpen, Disclosure: "low",
			WindowOpenAt:  time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
			WindowCloseAt: time.Date(2026, 9, 10, 18, 0, 0, 0, time.UTC),
		},
		Teams: []postgres.CampaignTeamRow{{ID: "team-a", Name: "Team A"}},
		Scenarios: []postgres.CampaignScenarioRow{
			{RevisionID: "sha256:abc", DisplayName: "L1-struts2", Ordinal: 0},
		},
	}}
	srv := newServer(store, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body campaignDetail
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "camp1", body.ID)
	require.Equal(t, "open", body.State)
	require.Len(t, body.Teams, 1)
	require.Equal(t, "team-a", body.Teams[0].ID)
	require.Len(t, body.Scenarios, 1)
	require.Equal(t, "sha256:abc", body.Scenarios[0].RevisionID)
}

// TestGetCampaignNotFound pins the 404 for an unknown campaign.
func TestGetCampaignNotFound(t *testing.T) {
	srv := newServer(&fakeStore{notFound: true}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/missing", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

// TestListCampaignsReturnsOverview pins the management console's overview: a
// flat, roster-free list of every campaign, state and window included.
func TestListCampaignsReturnsOverview(t *testing.T) {
	store := &fakeStore{campaigns: []postgres.CampaignRow{
		{
			ID: "camp1", Name: "L1 联测", State: campaign.StateOpen, Disclosure: "low",
			WindowOpenAt:  time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC),
			WindowCloseAt: time.Date(2026, 9, 10, 18, 0, 0, 0, time.UTC),
		},
		{ID: "camp2", Name: "medium", State: campaign.StateArchived, Disclosure: "high"},
	}}
	srv := newServer(store, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body campaignList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Campaigns, 2)
	require.Equal(t, "camp1", body.Campaigns[0].ID)
	require.Equal(t, "open", body.Campaigns[0].State)
	require.Equal(t, "archived", body.Campaigns[1].State)
	require.Equal(t, "high", body.Campaigns[1].Disclosure)
}

// TestListAssignmentsForTeamReturnsOverview pins the per-team overview: same
// assignmentList shape as the whole-campaign one, filtered to one team.
func TestListAssignmentsForTeamReturnsOverview(t *testing.T) {
	store := &fakeStore{assignments: []postgres.AssignmentRow{
		{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "camp1", TeamID: "team-a", ScenarioRevisionID: "rev1"}},
	}}
	observer := &fakeObserver{status: &campaign.TopologyStatus{Phase: campaign.PhaseReady}}
	srv := newServer(store, observer, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1/teams/team-a/assignments", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body assignmentList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "camp1", body.CampaignID)
	require.Len(t, body.Assignments, 1)
	require.Equal(t, "team-a", body.Assignments[0].TeamID)
}

// TestGetAssignmentByTripleReturnsSummary pins the access layer's key query:
// resolve "team X, scenario Y" to the single assignment summary.
func TestGetAssignmentByTripleReturnsSummary(t *testing.T) {
	store := &fakeStore{assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "camp1", TeamID: "team-a", ScenarioRevisionID: "rev1",
	}}}
	observer := &fakeObserver{status: &campaign.TopologyStatus{Phase: campaign.PhaseReady}}
	srv := newServer(store, observer, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1/teams/team-a/scenarios/rev1/assignment", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body assignmentSummary
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "asg-1", body.AssignmentID)
	require.Equal(t, "team-a", body.TeamID)
	require.Equal(t, "rev1", body.ScenarioRevisionID)
}

// TestGetAssignmentByTripleNotFound pins the 404 when the (campaign, team,
// scenario) triple has no assignment.
func TestGetAssignmentByTripleNotFound(t *testing.T) {
	srv := newServer(&fakeStore{notFound: true}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/campaigns/camp1/teams/team-a/scenarios/rev1/assignment", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}
