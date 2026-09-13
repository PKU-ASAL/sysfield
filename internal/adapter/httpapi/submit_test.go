package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/stretchr/testify/require"
)

// newSubmitServer builds a Server wired with a fixed team-token store and CTFd
// source so a submit test exercises the whole verify→score path.
func newSubmitServer(store store, tt *fakeTeamTokenStore, ctfdSrc ctfdSource, masterKey []byte) *Server {
	return New(store, &fakeObserver{}, nil, nil, nil, nil, nil, nil, nil, tt, masterKey).
		WithContestantPackage(ctfdSrc, "http://cf", "http://ctfd")
}

func TestContestantSubmitScoresFlag(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "flag", Digest: canary.ComputeDigest(masterKey, value)},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team-a", ScenarioRevisionID: "rev-9",
			CanaryFlags: []campaign.FlagSpec{{Name: "flag", Value: 100}},
		}},
	}
	tt := &fakeTeamTokenStore{teamToken: postgres.TeamToken{Token: "tok", Challenges: map[string]int{"flag": 7}}}
	srv := newSubmitServer(store, tt, &fakeCTFDSource{}, masterKey)

	token := access.SignContestantToken(masterKey, "camp1", "team-a")
	rec := doAuthRequest(t, srv, http.MethodPost, "/v1/contestant/assignments/asg-1/submit", token, `{"flag":"flag-abc-123"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var body submitResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "correct", body.Status)
}

func TestContestantSubmitForbidsOtherTeam(t *testing.T) {
	masterKey := []byte("test-master-key")
	store := &fakeStore{assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "camp1", TeamID: "team-b",
	}}}
	srv := newSubmitServer(store, &fakeTeamTokenStore{}, &fakeCTFDSource{}, masterKey)

	token := access.SignContestantToken(masterKey, "camp1", "team-a")
	rec := doAuthRequest(t, srv, http.MethodPost, "/v1/contestant/assignments/asg-1/submit", token, `{"flag":"x"}`)
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestContestantSubmitIncorrectFlag(t *testing.T) {
	masterKey := []byte("test-master-key")
	// No candidate matches this value, so identifyValue resolves nothing.
	store := &fakeStore{
		candidates: []canary.Candidate{},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team-a",
		}},
	}
	srv := newSubmitServer(store, &fakeTeamTokenStore{}, &fakeCTFDSource{}, masterKey)

	token := access.SignContestantToken(masterKey, "camp1", "team-a")
	rec := doAuthRequest(t, srv, http.MethodPost, "/v1/contestant/assignments/asg-1/submit", token, `{"flag":"not-a-flag"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var body submitResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "incorrect", body.Status)
}

func TestContestantSubmitMissingTeamToken(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "flag", Digest: canary.ComputeDigest(masterKey, value)},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team-a", ScenarioRevisionID: "rev-9",
			CanaryFlags: []campaign.FlagSpec{{Name: "flag", Value: 100}},
		}},
	}
	tt := &fakeTeamTokenStore{err: postgres.ErrNotFound}
	srv := newSubmitServer(store, tt, &fakeCTFDSource{}, masterKey)

	token := access.SignContestantToken(masterKey, "camp1", "team-a")
	rec := doAuthRequest(t, srv, http.MethodPost, "/v1/contestant/assignments/asg-1/submit", token, `{"flag":"flag-abc-123"}`)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
