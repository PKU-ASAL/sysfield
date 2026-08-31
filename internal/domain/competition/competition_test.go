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
