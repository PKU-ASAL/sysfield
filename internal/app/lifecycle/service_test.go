package lifecycle

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type repo struct {
	c            campaign.Campaign
	writes       int
	race         bool
	openDeadline time.Time
}

func (r *repo) GetCampaign(context.Context, string) (campaign.Campaign, int64, error) {
	return r.c, r.c.Version, nil
}
func (r *repo) UpdateCampaignState(_ context.Context, _ string, state campaign.State, _ int64) (bool, error) {
	if r.race {
		r.race = false
		r.c.State = campaign.StateArchived
		r.c.Version++
		return false, nil
	}
	r.writes++
	r.c.State = state
	r.c.Version++
	return true, nil
}
func (r *repo) OpenCampaign(_ context.Context, _ string, _ int64, deadline time.Time) (bool, error) {
	if r.race {
		r.race = false
		r.c.State = campaign.StateArchived
		r.c.Version++
		return false, nil
	}
	r.writes++
	r.openDeadline = deadline
	r.c.State = campaign.StateOpen
	r.c.Version++
	return true, nil
}
func (r *repo) FindExpiredCampaigns(context.Context, time.Time) ([]string, error) {
	return []string{"c"}, nil
}
func TestLifecycle(t *testing.T) {
	now := time.Now()
	for _, state := range []campaign.State{campaign.StateCommitted, campaign.StateOpen, campaign.StateClosed} {
		t.Run(string(state), func(t *testing.T) {
			r := &repo{c: campaign.Campaign{State: state, WindowCloseAt: now}}
			s := New(r, func() time.Time { return now }, 30*time.Minute)
			ids, err := s.Expire(t.Context())
			require.NoError(t, err)
			require.Equal(t, []string{"c"}, ids)
			require.Equal(t, campaign.StateArchived, r.c.State)
			_, err = s.Archive(t.Context(), "c")
			require.NoError(t, err)
			require.Equal(t, 1, r.writes)
		})
	}
}
func TestOpenConcurrentArchiveNeverReportsOpen(t *testing.T) {
	r := &repo{c: campaign.Campaign{State: campaign.StateCommitted, WindowCloseAt: time.Now().Add(time.Hour)}, race: true}
	_, err := New(r, time.Now, 30*time.Minute).Open(t.Context(), "c")
	require.ErrorIs(t, err, ErrInvalidState)
	require.Equal(t, campaign.StateArchived, r.c.State)
}
func TestExpiryRechecksExtendedDeadline(t *testing.T) {
	r := &repo{c: campaign.Campaign{State: campaign.StateOpen, WindowCloseAt: time.Now().Add(time.Hour)}}
	ids, err := New(r, time.Now, 30*time.Minute).Expire(t.Context())
	require.NoError(t, err)
	require.Empty(t, ids)
	require.Zero(t, r.writes)
}
func TestOpenRejectsExpiredAndArchiveRejectsDraft(t *testing.T) {
	r := &repo{c: campaign.Campaign{State: campaign.StateCommitted, WindowCloseAt: time.Now().Add(-time.Minute)}}
	_, err := New(r, time.Now, 30*time.Minute).Open(t.Context(), "c")
	require.ErrorIs(t, err, ErrInvalidState)
	r.c.State = campaign.StateDraft
	_, err = New(r, time.Now, 30*time.Minute).Archive(t.Context(), "c")
	require.ErrorIs(t, err, ErrInvalidState)
}

func TestOpenStartsReadyDeadlineAndCapsItAtCampaignClose(t *testing.T) {
	now := time.Date(2026, 9, 18, 9, 0, 0, 0, time.UTC)
	r := &repo{c: campaign.Campaign{State: campaign.StateCommitted, WindowCloseAt: now.Add(10 * time.Minute)}}
	state, err := New(r, func() time.Time { return now }, 30*time.Minute).Open(t.Context(), "c")
	require.NoError(t, err)
	require.Equal(t, campaign.StateOpen, state)
	require.Equal(t, now.Add(10*time.Minute), r.openDeadline)
}
