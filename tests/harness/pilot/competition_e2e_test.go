package pilot_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCompetitionE2EGateIsPartOfUnifiedPilotGate(t *testing.T) {
	script, err := os.ReadFile("competition-e2e.sh")
	require.NoError(t, err)
	require.Contains(t, string(script), "CYBERFIELD_COMPETITION_E2E=1")
	require.Contains(t, string(script), "^TestCompetitionPilot")
	require.Contains(t, string(script), "CYBERFIELD_COMPOSE_ENV_FILE")

	makefile, err := os.ReadFile(filepath.Join("..", "..", "..", "Makefile"))
	require.NoError(t, err)
	require.Contains(t, string(makefile), "sh tests/harness/pilot/competition-e2e.sh")
}
