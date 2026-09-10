package httpapi

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/stretchr/testify/require"
)

// TestCtfdVerifyMatchesPair pins the bridge's core rule: a value must resolve
// to exactly the (scenario_revision_id, flag_name) pair in the query string.
// The digest is computed over the submitted value against a candidate that
// carries a real FlagName, so Identify can resolve it.
func TestCtfdVerifyMatchesPair(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "web-flag", Digest: canary.ComputeDigest(masterKey, value)},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", CampaignID: "camp1", TeamID: "team-a", ScenarioRevisionID: "rev-9",
			CanaryFlags: []campaign.FlagSpec{{Name: "web-flag", Value: 100}},
		}},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	path := "/v1/ctfd/verify?scenario=" + url.QueryEscape("rev-9") + "&flag=web-flag"
	rec := doRequest(t, srv, http.MethodPost, path, `{"flag":"flag-abc-123"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.True(t, result.Success)
}

// TestCtfdVerifyWrongFlagName pins the cross-challenge guard: the value is a
// real canary but for a different flag name, so the bridge must reject it.
func TestCtfdVerifyWrongFlagName(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "records-flag", Digest: canary.ComputeDigest(masterKey, value)},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", ScenarioRevisionID: "rev-9",
			CanaryFlags: []campaign.FlagSpec{{Name: "records-flag", Value: 200}},
		}},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	path := "/v1/ctfd/verify?scenario=" + url.QueryEscape("rev-9") + "&flag=web-flag"
	rec := doRequest(t, srv, http.MethodPost, path, `{"flag":"flag-abc-123"}`)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Success)
}

// TestCtfdVerifyWrongScenario pins the cross-scenario guard: same flag name,
// different revision, must reject (e.g. L2 and L3 both declare web-flag).
func TestCtfdVerifyWrongScenario(t *testing.T) {
	masterKey := []byte("test-master-key")
	value := canary.Value("flag-abc-123")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "web-flag", Digest: canary.ComputeDigest(masterKey, value)},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", ScenarioRevisionID: "rev-L3",
			CanaryFlags: []campaign.FlagSpec{{Name: "web-flag", Value: 100}},
		}},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	path := "/v1/ctfd/verify?scenario=" + url.QueryEscape("rev-L2") + "&flag=web-flag"
	rec := doRequest(t, srv, http.MethodPost, path, `{"flag":"flag-abc-123"}`)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Success)
}

// TestCtfdVerifyInvalidValue pins that an unknown value is a clean false, not
// a 4xx/5xx — the bridge always answers 200 with success=false for anything
// that is not exactly the expected flag.
func TestCtfdVerifyInvalidValue(t *testing.T) {
	masterKey := []byte("test-master-key")
	store := &fakeStore{
		candidates: []canary.Candidate{
			{AssignmentID: "asg-1", FlagName: "web-flag", Digest: canary.ComputeDigest(masterKey, "real-flag")},
		},
		assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
			ID: "asg-1", ScenarioRevisionID: "rev-9",
		}},
	}
	srv := newServer(store, &fakeObserver{}, masterKey)

	path := "/v1/ctfd/verify?scenario=" + url.QueryEscape("rev-9") + "&flag=web-flag"
	rec := doRequest(t, srv, http.MethodPost, path, `{"flag":"wrong-flag"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Success)
}

// TestCtfdVerifyMissingParams pins that a config-broken URL (missing scenario
// or flag) is treated as a clean false, not a server error.
func TestCtfdVerifyMissingParams(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodPost, "/v1/ctfd/verify", `{"flag":"anything"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Success)
}

// TestCtfdVerifyMalformedBody pins that a non-JSON body is a clean false.
func TestCtfdVerifyMalformedBody(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)

	path := "/v1/ctfd/verify?scenario=rev-9&flag=web-flag"
	rec := doRequest(t, srv, http.MethodPost, path, `{`)
	require.Equal(t, http.StatusOK, rec.Code)

	var result ctfdVerifyResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.False(t, result.Success)
}
