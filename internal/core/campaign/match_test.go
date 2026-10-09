package campaign_test

import (
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
)

func validMatch() campaign.Match {
	return campaign.Match{ID: "match-1", CampaignID: "camp-1", AssignmentID: "assign-1", Seats: []campaign.MatchSeat{
		{ID: "seat-red", CampaignID: "camp-1", TeamID: "team-red", Role: campaign.SeatRed},
	}}
}

func TestMatchModesAndPairing(t *testing.T) {
	red := validMatch()
	require.NoError(t, red.Validate(campaign.ModeOffensive))
	require.ErrorIs(t, red.Validate(campaign.ModeAdversarial), campaign.ErrInvalidMatch)
	both := validMatch()
	both.Seats = append(both.Seats, campaign.MatchSeat{ID: "seat-blue", CampaignID: "camp-1", TeamID: "team-blue", Role: campaign.SeatBlue})
	require.NoError(t, both.Validate(campaign.ModeOffensive))
	require.NoError(t, both.Validate(campaign.ModeAdversarial))
	for name, mutate := range map[string]func(*campaign.Match){
		"no red":           func(m *campaign.Match) { m.Seats = m.Seats[1:] },
		"same team":        func(m *campaign.Match) { m.Seats[1].TeamID = m.Seats[0].TeamID },
		"same seat id":     func(m *campaign.Match) { m.Seats[1].ID = m.Seats[0].ID },
		"cross campaign":   func(m *campaign.Match) { m.Seats[1].CampaignID = "other" },
		"duplicate red":    func(m *campaign.Match) { m.Seats[1].Role = campaign.SeatRed },
		"unknown role":     func(m *campaign.Match) { m.Seats[1].Role = "judge" },
		"empty team":       func(m *campaign.Match) { m.Seats[0].TeamID = "" },
		"empty assignment": func(m *campaign.Match) { m.AssignmentID = "" },
		"empty match":      func(m *campaign.Match) { m.ID = "" },
		"empty campaign":   func(m *campaign.Match) { m.CampaignID = "" },
		"empty seat":       func(m *campaign.Match) { m.Seats[0].ID = "" },
		"extra seat":       func(m *campaign.Match) { m.Seats = append(m.Seats, m.Seats[1]) },
	} {
		t.Run(name, func(t *testing.T) {
			m := both
			m.Seats = append([]campaign.MatchSeat(nil), both.Seats...)
			mutate(&m)
			require.ErrorIs(t, m.Validate(campaign.ModeOffensive), campaign.ErrInvalidMatch)
		})
	}
	require.ErrorIs(t, both.Validate("adversal"), campaign.ErrInvalidMatch)
}

func TestFinalizedPairingCannotBeChanged(t *testing.T) {
	m := validMatch()
	m.Seats = append(m.Seats, campaign.MatchSeat{ID: "seat-blue", CampaignID: m.CampaignID, TeamID: "team-blue", Role: campaign.SeatBlue})
	original := m
	require.NoError(t, m.Finalize(campaign.ModeOffensive))
	require.True(t, m.Finalized)
	require.NoError(t, m.CheckReplacement(m, campaign.ModeOffensive))
	reordered := m
	reordered.Seats = []campaign.MatchSeat{m.Seats[1], m.Seats[0]}
	require.NoError(t, m.CheckReplacement(reordered, campaign.ModeOffensive))
	changed := m
	changed.AssignmentID = "other"
	require.ErrorIs(t, m.CheckReplacement(changed, campaign.ModeOffensive), campaign.ErrFrozenMatch)
	changed = m
	changed.Finalized = false
	require.ErrorIs(t, m.CheckReplacement(changed, campaign.ModeOffensive), campaign.ErrFrozenMatch)
	changed = m
	changed.Seats = []campaign.MatchSeat{{ID: "other-seat", CampaignID: m.CampaignID, TeamID: "other-team", Role: campaign.SeatRed}}
	require.ErrorIs(t, m.CheckReplacement(changed, campaign.ModeOffensive), campaign.ErrFrozenMatch)
	require.NoError(t, original.CheckReplacement(changed, campaign.ModeOffensive))
	invalid := validMatch()
	require.Error(t, invalid.Finalize(campaign.ModeAdversarial))
	require.False(t, invalid.Finalized)
}

func TestCampaignModeFrozenAfterCommit(t *testing.T) {
	require.NoError(t, campaign.ValidateModeChange(campaign.StateDraft, campaign.ModeOffensive, campaign.ModeAdversarial))
	for _, state := range campaign.AllStates() {
		if state == campaign.StateDraft {
			continue
		}
		require.ErrorIs(t, campaign.ValidateModeChange(state, campaign.ModeOffensive, campaign.ModeAdversarial), campaign.ErrFrozenMode)
		require.NoError(t, campaign.ValidateModeChange(state, campaign.ModeOffensive, campaign.ModeOffensive))
	}
	require.Error(t, campaign.ValidateModeChange(campaign.StateDraft, campaign.ModeOffensive, "unknown"))
	require.Error(t, campaign.ValidateModeChange("unknown", campaign.ModeOffensive, campaign.ModeOffensive))
}
