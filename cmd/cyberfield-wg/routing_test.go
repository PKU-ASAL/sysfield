package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOverlayForwardRules(t *testing.T) {
	require.Equal(t, [][]string{
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-j", "ACCEPT"},
		{"-o", "cfwg0", "-d", "100.64.0.0/24", "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
	}, overlayForwardRules())
}
