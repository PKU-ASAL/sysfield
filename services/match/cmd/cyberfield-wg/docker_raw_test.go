package main

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestDockerDirectRoutingExceptionIsRestrictedToAuthenticatedTunnel(t *testing.T) {
	expected := iptablesRule{table: "raw", chain: "PREROUTING", args: []string{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "10.204.0.0/14", "-m", "comment", "--comment", "cyberfield-authenticated-tunnel", "-j", "ACCEPT"}}
	require.Contains(t, ownedRoutingRules(39820), expected)
	// The raw-table exception does not replace per-peer filtering or the filter
	// table's management isolation. No physical ingress or broad Docker rule changes.
	require.Contains(t, forwardIsolationRules(), []string{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "172.16.0.0/12", "-j", "DROP"})
}
