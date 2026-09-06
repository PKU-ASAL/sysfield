package open_test

import (
	"context"
	"errors"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/open"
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

// fakeStateStore records the UpdateCampaignState call Open makes.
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

func TestOpenCommittedCampaignSucceeds(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateCommitted), version: 5}
	store := &fakeStateStore{ok: true}
	u := open.New(catalog, store)

	state, err := u.Open(t.Context(), "camp1")
	require.NoError(t, err)
	require.Equal(t, campaign.StateOpen, state)
	require.True(t, store.called)
	require.Equal(t, "camp1", store.gotID)
	require.Equal(t, campaign.StateOpen, store.gotState)
	require.Equal(t, int64(5), store.gotVersion)
}

func TestOpenAlreadyOpenIsIdempotent(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateOpen), version: 9}
	store := &fakeStateStore{ok: true}
	u := open.New(catalog, store)

	state, err := u.Open(t.Context(), "camp1")
	require.NoError(t, err)
	require.Equal(t, campaign.StateOpen, state)
	require.False(t, store.called, "an already-open campaign must not hit the store")
}

func TestOpenLostCASIsBenign(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateCommitted), version: 3}
	store := &fakeStateStore{ok: false}
	u := open.New(catalog, store)

	state, err := u.Open(t.Context(), "camp1")
	require.NoError(t, err, "a lost CAS is a benign no-op, not an error")
	require.Equal(t, campaign.StateOpen, state)
	require.True(t, store.called)
}

func TestOpenRejectsNeverCommittedStates(t *testing.T) {
	for _, s := range []campaign.State{campaign.StateDraft, campaign.StateClosed, campaign.StateArchived, campaign.StateDiscarded} {
		t.Run(string(s), func(t *testing.T) {
			catalog := &fakeCatalog{campaign: campaignIn(s), version: 1}
			store := &fakeStateStore{ok: true}
			u := open.New(catalog, store)

			_, err := u.Open(t.Context(), "camp1")
			require.ErrorIs(t, err, open.ErrInvalidState)
			require.False(t, store.called, "an invalid state must not reach the store")
		})
	}
}

func TestOpenNotFoundReturnsSentinel(t *testing.T) {
	catalog := &fakeCatalog{err: campaign.ErrNotFound}
	store := &fakeStateStore{ok: true}
	u := open.New(catalog, store)

	_, err := u.Open(t.Context(), "missing")
	require.ErrorIs(t, err, campaign.ErrNotFound)
	require.False(t, store.called)
}

func TestOpenCatalogErrorPropagates(t *testing.T) {
	catalog := &fakeCatalog{err: errors.New("db down")}
	store := &fakeStateStore{ok: true}
	u := open.New(catalog, store)

	_, err := u.Open(t.Context(), "camp1")
	require.Error(t, err)
	require.False(t, store.called)
}

func TestOpenStoreErrorPropagates(t *testing.T) {
	catalog := &fakeCatalog{campaign: campaignIn(campaign.StateCommitted), version: 1}
	store := &fakeStateStore{err: errors.New("db down")}
	u := open.New(catalog, store)

	_, err := u.Open(t.Context(), "camp1")
	require.Error(t, err)
	require.True(t, store.called)
}
