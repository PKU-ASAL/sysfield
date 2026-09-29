package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestIsolationRules(t *testing.T) {
	require.Equal(t, [][]string{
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
	for _, args := range legacyInputIsolationRules() {
		require.NotContains(t, rules, iptablesRule{table: "filter", chain: "INPUT", args: args})
	}
}

// Exercise the actual cleanup command path without touching the host firewall.
// The fake iptables deletes one exact rule per call, like iptables -D does.
func TestRemoveLegacyRoutingRules(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "rules")
	logPath := filepath.Join(dir, "calls")
	fake := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$IPTABLES_TEST_LOG"
status=0
awk -v target="$*" '
    !removed && $0 == target { removed = 1; next }
    { print }
    END { if (!removed) exit 1 }
' "$IPTABLES_TEST_STATE" > "$IPTABLES_TEST_STATE.next" || status=$?
mv "$IPTABLES_TEST_STATE.next" "$IPTABLES_TEST_STATE"
exit "$status"
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "iptables"), []byte(fake), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("IPTABLES_TEST_STATE", statePath)
	t.Setenv("IPTABLES_TEST_LOG", logPath)

	command := func(args []string) string {
		return "-t filter -D INPUT " + strings.Join(args, " ")
	}
	// Keep the current isolation rule and unrelated operator rules intact.
	preserved := command(inputIsolationRules()[0]) + "\n" +
		"-t filter -D INPUT -s 192.0.2.0/24 -j DROP\n"
	initial := preserved
	for _, args := range legacyInputIsolationRules() {
		initial += strings.Repeat(command(args)+"\n", 2)
	}
	require.NoError(t, os.WriteFile(statePath, []byte(initial), 0o600))

	removeLegacyRoutingRules()
	got, err := os.ReadFile(statePath)
	require.NoError(t, err)
	require.Equal(t, preserved, string(got))
	calls, err := os.ReadFile(logPath)
	require.NoError(t, err)
	for _, args := range legacyInputIsolationRules() {
		// Two successful deletions, then one failed deletion ends the loop.
		require.Equal(t, 3, strings.Count(string(calls), command(args)+"\n"))
	}

	// Repeating cleanup when the old rules are absent must be harmless.
	removeLegacyRoutingRules()
	got, err = os.ReadFile(statePath)
	require.NoError(t, err)
	require.Equal(t, preserved, string(got))
	calls, err = os.ReadFile(logPath)
	require.NoError(t, err)
	for _, args := range legacyInputIsolationRules() {
		require.Equal(t, 4, strings.Count(string(calls), command(args)+"\n"))
	}
}
