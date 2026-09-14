package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// fakeOpener is an in-memory stand-in for the open use case. It records the
// campaign id it was handed and returns a fixed state (or error), so a handler
// test never touches a database.
type fakeOpener struct {
	state campaign.State
	err   error
	gotID string
}

func (f *fakeOpener) Open(_ context.Context, campaignID string) (campaign.State, error) {
	f.gotID = campaignID
	if f.err != nil {
		return "", f.err
	}
	return f.state, nil
}

func newOpenServer(op opener) *Server {
	return New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: nil, Archiver: nil, Opener: op, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})
}

func TestOpenCampaignReturns200AndState(t *testing.T) {
	opener := &fakeOpener{state: campaign.StateOpen}
	srv := newOpenServer(opener)

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/camp1/open", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var result openCampaignResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "camp1", result.CampaignID)
	require.Equal(t, "open", result.State)
	require.Equal(t, "camp1", opener.gotID)
}

func TestOpenCampaignNotFoundReturns404(t *testing.T) {
	srv := newOpenServer(&fakeOpener{err: campaign.ErrNotFound})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/missing/open", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestOpenCampaignInvalidStateReturns409(t *testing.T) {
	srv := newOpenServer(&fakeOpener{err: lifecycle.ErrInvalidState})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/draft-camp/open", "")
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestOpenCampaignInternalErrorReturns500(t *testing.T) {
	srv := newOpenServer(&fakeOpener{err: context.Canceled})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/camp1/open", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
