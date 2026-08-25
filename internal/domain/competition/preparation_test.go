package competition

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreparationAttemptSandboxIDIsScopedToPreparationItemAndAttempt(t *testing.T) {
	base, err := PreparationAttemptSandboxID("prep-competition-a", "item-team-a-challenge-a", 1)
	require.NoError(t, err)
	require.NotEmpty(t, base)

	otherPreparation, err := PreparationAttemptSandboxID("prep-competition-b", "item-team-a-challenge-a", 1)
	require.NoError(t, err)
	otherItem, err := PreparationAttemptSandboxID("prep-competition-a", "item-team-b-challenge-a", 1)
	require.NoError(t, err)
	otherAttempt, err := PreparationAttemptSandboxID("prep-competition-a", "item-team-a-challenge-a", 2)
	require.NoError(t, err)

	require.NotEqual(t, base, otherPreparation)
	require.NotEqual(t, base, otherItem)
	require.NotEqual(t, base, otherAttempt)
	require.Regexp(t, `^[A-Za-z0-9_-]+$`, base)
}

func TestPreparationAttemptSandboxIDRejectsIncompleteOwnership(t *testing.T) {
	for _, tc := range []struct {
		preparationID string
		itemID        string
		attempt       int
	}{
		{"", "item", 1},
		{"preparation", "", 1},
		{"preparation", "item", 0},
	} {
		_, err := PreparationAttemptSandboxID(tc.preparationID, tc.itemID, tc.attempt)
		require.ErrorIs(t, err, ErrInvalidPreparationItem)
	}
}
