package pilot_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestartRecoveryCoversSysboxControlAndExecutionPlanes(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("restart-recovery.sh"))
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, "sysbox-api")
	require.Contains(t, script, "sysbox-agent")
}
