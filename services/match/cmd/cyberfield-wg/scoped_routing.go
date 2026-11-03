package main

import (
	"fmt"
	"os/exec"
)

// VM traffic uses a dedicated mark so its NAT rule can be scoped independently
// from the default Docker overlay. These helpers keep the opt-in path explicit;
// the default deployment continues to use the existing routing rules.
const vmE2ENATMark = "0xCF2026/0xFFFFFFFF"

func inputIsolationRulesForScope(scoped bool) [][]string {
	if !scoped {
		return inputIsolationRules()
	}
	return [][]string{{"-i", tunName, "-s", overlayCIDR, "-d", managementCIDR, "-j", "DROP"}}
}

func forwardIsolationRulesForScope(scoped bool) [][]string {
	if !scoped {
		return forwardIsolationRules()
	}
	return [][]string{{"-i", tunName, "-s", overlayCIDR, "-d", managementCIDR, "-j", "DROP"}}
}

func ownedRoutingRulesForScope(wgPort uint16, scoped bool) []iptablesRule {
	if !scoped {
		return ownedRoutingRules(wgPort)
	}
	out := []iptablesRule{
		{table: "nat", chain: "POSTROUTING", args: []string{"-m", "mark", "--mark", vmE2ENATMark, "-j", "MASQUERADE"}},
		{table: "filter", chain: "INPUT", args: []string{"-s", "169.254.240.2/32", "-d", "169.254.240.1/32", "-p", "udp", "--dport", fmt.Sprint(wgPort), "-j", "ACCEPT"}},
	}
	out = append(out, iptablesRule{table: "mangle", chain: "FORWARD", args: vmE2ENATMarkRule()})
	out = append(out, mapRules("filter", "INPUT", inputIsolationRulesForScope(true))...)
	out = append(out, mapRules("filter", "FORWARD", forwardIsolationRulesForScope(true))...)
	return out
}

func mapRules(table, chain string, rules [][]string) []iptablesRule {
	out := make([]iptablesRule, 0, len(rules))
	for _, rule := range rules {
		out = append(out, iptablesRule{table: table, chain: chain, args: rule})
	}
	return out
}

func vmE2ENATMarkRule() []string {
	return []string{"-i", tunName, "-s", overlayCIDR, "-j", "MARK", "--set-xmark", vmE2ENATMark}
}

func setupRoutingForScope(policy forwardPolicy, wgPort uint16, scoped bool) error {
	// Keep the established mainline firewall setup and add the scoped chain
	// protection after it. The scoped peer chain itself is fail-closed.
	if err := setupRouting(policy, wgPort); err != nil {
		return err
	}
	if !scoped {
		return nil
	}
	return ensureInsertedMangleRule(vmE2ENATMarkRule())
}

func ensureInsertedMangleRule(rule []string) error {
	check := append([]string{"-t", "mangle", "-C", "FORWARD"}, rule...)
	if err := exec.Command("iptables", check...).Run(); err == nil {
		return nil
	}
	args := append([]string{"-t", "mangle", "-I", "FORWARD", "1"}, rule...)
	if out, err := exec.Command("iptables", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("insert mangle/FORWARD rule: %w: %s", err, out)
	}
	return nil
}

func cleanupRoutingForScope(policy forwardPolicy, wgPort uint16, scoped bool) {
	if scoped {
		_ = exec.Command("iptables", "-t", "mangle", "-D", "FORWARD").Run()
	}
	cleanupRouting(policy, wgPort)
}
