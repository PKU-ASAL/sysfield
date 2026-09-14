package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/stretchr/testify/require"
)

// fakeBuilder is an in-memory stand-in for the build use case. It records the
// master key and decoded input it was handed and returns a fixed result (or
// error), so a handler test never touches a database.
type fakeBuilder struct {
	result     buildcampaign.Result
	err        error
	gotKey     []byte
	gotInput   buildcampaign.Input
	addTeamID  string
	addTeamErr error
}

func (f *fakeBuilder) Build(_ context.Context, masterKey []byte, input buildcampaign.Input) (buildcampaign.Result, error) {
	f.gotKey = append([]byte(nil), masterKey...)
	f.gotInput = input
	if f.err != nil {
		return buildcampaign.Result{}, f.err
	}
	return f.result, nil
}

func (f *fakeBuilder) AddTeam(_ context.Context, _ []byte, _ buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error) {
	if f.addTeamErr != nil {
		return buildcampaign.AddTeamResult{}, f.addTeamErr
	}
	return buildcampaign.AddTeamResult{TeamID: f.addTeamID, AssignmentCount: 1}, nil
}

func TestBuildCampaignReturns201(t *testing.T) {
	masterKey := testKey
	builder := &fakeBuilder{result: buildcampaign.Result{CampaignID: "spring25"}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: builder, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: masterKey})

	body := `{
		"campaign_id": "spring25",
		"name": "Spring 2025",
		"max_teams": 10,
		"scenarios": [{"revision_id": "sha256:rev1", "display_name": "RCE 单节点"}],
		"window_open_at": "2026-09-06T09:00:00Z",
		"window_close_at": "2026-09-06T12:00:00Z"
	}`

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns", body)
	require.Equal(t, http.StatusCreated, rec.Code)

	var result buildCampaignResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "spring25", result.CampaignID)

	require.Equal(t, masterKey, builder.gotKey)
	require.Equal(t, "spring25", builder.gotInput.CampaignID)
	require.Equal(t, "Spring 2025", builder.gotInput.Name)
	require.Equal(t, 10, builder.gotInput.MaxTeams)
	require.Len(t, builder.gotInput.Scenarios, 1)
	require.Equal(t, "sha256:rev1", builder.gotInput.Scenarios[0].RevisionID)
	require.Equal(t, "RCE 单节点", builder.gotInput.Scenarios[0].DisplayName)
}

func TestBuildCampaignInvalidRosterReturns400(t *testing.T) {
	builder := &fakeBuilder{err: buildcampaign.ErrInvalidCampaign}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: builder, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns", `{"campaign_id":"","name":""}`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestBuildCampaignInternalErrorReturns500(t *testing.T) {
	builder := &fakeBuilder{err: context.Canceled}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: builder, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns", `{"campaign_id":"spring25"}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestBuildCampaignMalformedBodyReturns400(t *testing.T) {
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: &fakeBuilder{}, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})
	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns", `{`)
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAddTeamEnsuresCaptain(t *testing.T) {
	builder := &fakeBuilder{addTeamID: "team-x"}
	ctfdSrc := &fakeCTFDSource{}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: builder, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: &fakeTeamTokenStore{}, MasterKey: testKey}).
		WithContestantPackage(ctfdSrc, "http://cyberfield", "http://ctfd")

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/e2e/teams", `{"name":"Team X"}`)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "e2e", ctfdSrc.ensureCaptainGot.campaignID)
	require.Equal(t, "team-x", ctfdSrc.ensureCaptainGot.teamID)
	require.Equal(t, "Team X", ctfdSrc.ensureCaptainGot.teamName)
}
