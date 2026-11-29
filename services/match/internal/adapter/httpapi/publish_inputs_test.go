package httpapi

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// A bundle may need a deployment secret in a provisioner environment without
// that secret being a scoring objective: the scenario's domain recovery
// password is the motivating case, because scripts that embed it are readable
// by anyone who reaches the node. Such a value is declared under inputs and
// must reach the apply inputs map without appearing on the scoring board.
func TestParseCanaryFlagsFoldsNonScoredInputsIntoApplyInputs(t *testing.T) {
	raw := []byte(`canary:
  flags:
    - name: portal-flag
      node: app
      value: 100
  inputs:
    - name: l4-admin-password
      node: dc01
      value: 500
`)
	flags, err := parseCanaryFlags(raw)
	require.NoError(t, err)
	require.Len(t, flags, 2)
	require.Equal(t, "portal-flag", flags[0].Name)
	require.Equal(t, 100, flags[0].Value)
	require.Equal(t, "l4-admin-password", flags[1].Name)
	require.Equal(t, 0, flags[1].Value, "a non-scored input must not carry an award, whatever the file says")
}

func TestParseCanaryFlagsKeepsFlagOnlyFilesUnchanged(t *testing.T) {
	raw := []byte(`canary:
  flags:
    - name: flag
      node: portal
      value: 100
`)
	flags, err := parseCanaryFlags(raw)
	require.NoError(t, err)
	require.Len(t, flags, 1)
	require.Equal(t, "flag", flags[0].Name)
}
