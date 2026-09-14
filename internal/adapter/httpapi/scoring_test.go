package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

func scoringServer() (*Server, *fakeCTFDSource, *fakeOpener) {
	store := &fakeStore{campaignDetail: postgres.CampaignDetailRow{Campaign: campaign.Campaign{ID: "new", State: campaign.StateOpen, WindowOpenAt: time.Now().Add(-time.Hour), WindowCloseAt: time.Now().Add(time.Hour)}, Scenarios: []postgres.CampaignScenarioRow{{RevisionID: "rev1"}, {RevisionID: "rev2"}}}, assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{ID: "a", CampaignID: "new", TeamID: "team", ScenarioRevisionID: "rev1", Active: true}}}
	source := &fakeCTFDSource{challengeID: 9, bundle: ctfd.Bundle{WireGuardConfig: "fixture", Challenges: []ctfd.ChallengeRef{{FlagName: "flag", ChallengeID: 9}}}}
	op := &fakeOpener{state: campaign.StateOpen}
	s := newServer(store, &fakeObserver{}, nil).WithContestantPackage(source, "http://cyberfieldd:39880", "http://ctfd:8000")
	s.scenarios = &fakeScenarioReader{rev: scenario.Revision{Metadata: map[string]string{"name": "Example"}}, flags: []campaign.FlagSpec{{Name: "flag", Value: 100}}}
	s.builder = &fakeBuilder{result: buildcampaign.Result{CampaignID: "new"}}
	s.opener = op
	return s, source, op
}
func TestBuildSyncsAllCommittedScenarioMappings(t *testing.T) {
	s, source, _ := scoringServer()
	rec := doRequest(t, s, http.MethodPost, "/v1/campaigns", `{"campaign_id":"new"}`)
	require.Equal(t, 201, rec.Code)
	require.Len(t, source.syncSpecs, 2)
	require.Equal(t, "new", source.syncSpecs[0].CampaignID)
	require.Equal(t, "rev1", source.syncSpecs[0].RevisionID)
	require.Equal(t, 100, source.syncSpecs[0].Flags[0].Value)
}
func TestScoringFailureKeepsCreatedCampaignAndPreventsOpening(t *testing.T) {
	s, source, op := scoringServer()
	source.syncErr = context.DeadlineExceeded
	rec := doRequest(t, s, http.MethodPost, "/v1/campaigns", `{"campaign_id":"new"}`)
	require.Equal(t, 201, rec.Code)
	var body buildCampaignResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "new", body.CampaignID)
	require.NotEmpty(t, body.ScoringSyncError)
	rec = doRequest(t, s, http.MethodPost, "/v1/campaigns/new/open", "")
	require.Equal(t, 502, rec.Code)
	require.Empty(t, op.gotID)
	source.syncErr = nil
	rec = doRequest(t, s, http.MethodPost, "/v1/campaigns/new/open", "")
	require.Equal(t, 200, rec.Code)
	require.Equal(t, "new", op.gotID)
}
func TestPackageRepairsHistoricalScoringMapping(t *testing.T) {
	s, source, _ := scoringServer()
	rec := doRequest(t, s, http.MethodPost, "/v1/assignments/a/provision", "")
	require.Equal(t, 200, rec.Code, rec.Body.String())
	require.Len(t, source.syncSpecs, 1)
	require.Equal(t, "rev1", source.syncSpecs[0].RevisionID)
}
func TestPackageClearlyRejectsUnopenedCampaign(t *testing.T) {
	s, source, _ := scoringServer()
	s.campaigns.(*fakeStore).campaignDetail.Campaign.State = campaign.StateCommitted
	rec := doRequest(t, s, http.MethodPost, "/v1/assignments/a/provision", "")
	require.Equal(t, 409, rec.Code)
	require.Contains(t, rec.Body.String(), "请先开赛")
	require.Empty(t, source.syncSpecs)
}
