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

// fakeArchiver is an in-memory stand-in for the archive use case. It records
// the campaign id it was handed and returns a fixed state (or error), so a
// handler test never touches a database.
type fakeArchiver struct {
	state campaign.State
	err   error
	gotID string
}

func (f *fakeArchiver) Archive(_ context.Context, campaignID string) (campaign.State, error) {
	f.gotID = campaignID
	if f.err != nil {
		return "", f.err
	}
	return f.state, nil
}

func newArchiveServer(a archiver) *Server {
	return New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: nil, Archiver: a, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})
}

func TestArchiveCampaignReturns200AndState(t *testing.T) {
	archiver := &fakeArchiver{state: campaign.StateArchived}
	srv := newArchiveServer(archiver)

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/camp1/archive", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var result archiveCampaignResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "camp1", result.CampaignID)
	require.Equal(t, "archived", result.State)
	require.Equal(t, "camp1", archiver.gotID)
}

func TestArchiveCampaignNotFoundReturns404(t *testing.T) {
	srv := newArchiveServer(&fakeArchiver{err: campaign.ErrNotFound})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/missing/archive", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestArchiveCampaignInvalidStateReturns409(t *testing.T) {
	srv := newArchiveServer(&fakeArchiver{err: lifecycle.ErrInvalidState})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/draft-camp/archive", "")
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestArchiveCampaignInternalErrorReturns500(t *testing.T) {
	srv := newArchiveServer(&fakeArchiver{err: context.Canceled})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/camp1/archive", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
