package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsolationRules(t *testing.T) {
	require.Equal(t, [][]string{
		{"-i", "cfwg0", "-j", "DROP"},
		{"-s", "10.204.0.0/14", "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "DROP"},
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, inputIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "10.204.0.0/14", "-d", "172.16.0.0/12", "-j", "DROP"},
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, forwardIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "172.30.252.0/24", "-p", "tcp", "-m", "multiport", "--dports", "3100,39090,9115,39876,39881", "-j", "DROP"},
	}, dshInputIsolationRules())
	require.Equal(t, [][]string{
		{"-s", "172.30.252.0/24", "-d", "172.16.0.0/12", "-j", "DROP"},
	}, dshForwardIsolationRules())
}

func TestLegacyInputIsolationRules(t *testing.T) {
	require.Equal(t, [][]string{
		{"-i", "cfwg0", "-s", "100.64.0.0/24", "-d", "10.204.0.0/14", "-j", "DROP"},
		{"-s", "10.204.0.0/14", "-j", "DROP"},
		{"-s", "10.204.0.0/14", "-m", "conntrack", "--ctstate", "NEW", "-j", "DROP"},
	}, legacyInputIsolationRules())
}

func TestOwnedRoutingRules(t *testing.T) {
	rules := ownedRoutingRules(49873)
	require.Contains(t, rules, iptablesRule{table: "filter", chain: "INPUT", args: []string{"-p", "udp", "--dport", "49873", "-j", "ACCEPT"}})
	require.Contains(t, rules, iptablesRule{table: "nat", chain: "POSTROUTING", args: []string{"-s", "100.64.0.0/24", "-j", "MASQUERADE"}})
	require.Contains(t, rules, iptablesRule{table: "filter", chain: "INPUT", args: []string{"-s", "10.204.0.0/14", "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "DROP"}})
	require.NotContains(t, rules, iptablesRule{table: "filter", chain: "INPUT", args: legacyInputIsolationRules()[0]})
}
