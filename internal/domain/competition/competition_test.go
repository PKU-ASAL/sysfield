package competition

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewCompetitionDefaultsToCompetitionKind(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, CompetitionKindCompetition, c.Kind)
}

func TestCompetitionValidateRejectsUnknownKind(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	c.Kind = CompetitionKind("bogus")
	require.ErrorIs(t, c.Validate(), ErrInvalidCompetition)
}

func TestCompetitionDiscardFromDraft(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Discard(time.Now().UTC()))
	require.Equal(t, CompetitionDiscarded, c.State)
	require.Equal(t, int64(2), c.Version)
}

func TestCompetitionDiscardFromFrozen(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Freeze(time.Now().UTC()))
	require.NoError(t, c.Discard(time.Now().UTC()))
	require.Equal(t, CompetitionDiscarded, c.State)
	require.Equal(t, int64(3), c.Version)
}

func TestCompetitionDiscardRejectsRunning(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Freeze(time.Now().UTC()))
	require.NoError(t, c.BeginPreparation(true, time.Now().UTC()))
	require.NoError(t, c.MarkReady(1, 1, time.Now().UTC()))
	require.NoError(t, c.Open(time.Now().UTC()))
	require.ErrorIs(t, c.Discard(time.Now().UTC()), ErrCompetitionTransition)
}

func TestCompetitionValidateAcceptsDiscarded(t *testing.T) {
	c, err := NewCompetition("c1", "C1", time.Now().UTC())
	require.NoError(t, err)
	require.NoError(t, c.Discard(time.Now().UTC()))
	require.NoError(t, c.Validate())
}
