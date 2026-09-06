package archive_test

import (
	"context"
	"errors"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/archive"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// fakeCatalog resolves a fixed campaign and version (or a fixed error).
type fakeCatalog struct {
	campaign campaign.Campaign
	version  int64
	err      error
}

func (f *fakeCatalog) GetCampaign(context.Context, string) (campaign.Campaign, int64, error) {
	return f.campaign, f.version, f.err
}

// fakeStateStore records the UpdateCampaignState call Archive makes.
type fakeStateStore struct {
	gotID      string
	gotState   campaign.State
	gotVersion int64
	ok         bool
	err        error
	called     bool
}

func (f *fakeStateStore) UpdateCampaignState(_ context.Context, campaignID string, to campaign.State, expectedVersion int64) (bool, error) {
	f.called = true
	f.gotID = campaignID
	f.gotState = to
	f.gotVersion = expectedVersion
	return f.ok, f.err
}

func campaignIn(state campaign.State) campaign.Campaign {
	return campaign.Campaign{ID: "camp1", Name: "Camp", State: state}
}

func TestArchiveClosedCampaignSucceeds(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateClosed), version: 5}
	store := &fakeStateStore{ok: true}
	u := archive.New(catalog, store)

	state, err := u.Archive(t.Context(), "camp1")
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, state)
	require.True(t, store.called)
	require.Equal(t, "camp1", store.gotID)
	require.Equal(t, campaign.StateArchived, store.gotState)
	require.Equal(t, int64(5), store.gotVersion)
}

func TestArchiveOpenCampaignClosesThenArchives(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateOpen), version: 2}
	store := &fakeStateStore{ok: true}
	u := archive.New(catalog, store)

	state, err := u.Archive(t.Context(), "camp1")
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, state)
	require.True(t, store.called)
	require.Equal(t, campaign.StateArchived, store.gotState)
	require.Equal(t, int64(2), store.gotVersion)
}

func TestArchiveAlreadyArchivedIsIdempotent(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateArchived), version: 9}
	store := &fakeStateStore{ok: true}
	u := archive.New(catalog, store)

	state, err := u.Archive(t.Context(), "camp1")
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, state)
	require.False(t, store.called, "an already-archived campaign must not hit the store")
}

func TestArchiveLostCASIsBenign(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateClosed), version: 3}
	store := &fakeStateStore{ok: false}
	u := archive.New(catalog, store)

	state, err := u.Archive(t.Context(), "camp1")
	require.NoError(t, err, "a lost CAS is a benign no-op, not an error")
	require.Equal(t, campaign.StateArchived, state)
	require.True(t, store.called)
}

func TestArchiveRejectsNeverOpenedStates(t *testing.T) {
	for _, s := range []campaign.State{campaign.StateDraft, campaign.StateCommitted, campaign.StateDiscarded} {
		t.Run(string(s), func(t *testing.T) {
			catalog := &fakeCatalog{campaign: campaignIn(s), version: 1}
			store := &fakeStateStore{ok: true}
			u := archive.New(catalog, store)

			_, err := u.Archive(t.Context(), "camp1")
			require.ErrorIs(t, err, archive.ErrInvalidState)
			require.False(t, store.called, "an invalid state must not reach the store")
		})
	}
}

func TestArchiveNotFoundReturnsSentinel(t *testing.T) {
	catalog := &fakeCatalog{err: archive.ErrCampaignNotFound}
	store := &fakeStateStore{ok: true}
	u := archive.New(catalog, store)

	_, err := u.Archive(t.Context(), "missing")
	require.ErrorIs(t, err, archive.ErrCampaignNotFound)
	require.False(t, store.called)
}

func TestArchiveCatalogErrorPropagates(t *testing.T) {
	catalog := &fakeCatalog{err: errors.New("db down")}
	store := &fakeStateStore{ok: true}
	u := archive.New(catalog, store)

	_, err := u.Archive(t.Context(), "camp1")
	require.Error(t, err)
	require.False(t, store.called)
}

func TestArchiveStoreErrorPropagates(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateClosed), version: 1}
	store := &fakeStateStore{err: errors.New("db down")}
	u := archive.New(catalog, store)

	_, err := u.Archive(t.Context(), "camp1")
	require.Error(t, err)
	require.True(t, store.called)
}
