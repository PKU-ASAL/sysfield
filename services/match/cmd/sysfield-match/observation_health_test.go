package main

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestObservationDisabledDoesNotContactSourceOrDatabase(t *testing.T) {
	t.Setenv("SYSFIELD_OBSERVATION_EXPECTED", "false")
	health, err := observationHealth(nil, "http://unreachable.invalid")(context.Background())
	require.NoError(t, err)
	require.False(t, health.Enabled)
}
