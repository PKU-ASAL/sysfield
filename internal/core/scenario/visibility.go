// Package scenario: contestant visibility policy for restricted scenarios.
//
// metadata.yaml's flat string map carries three optional keys (see the
// skylark-dark design document chapter 15):
//
//	contestant_view         "legacy" (default) | "entry-only"
//	contestant_entry_nodes  comma-separated node names (entry-only only)
//	contestant_entry_ports  comma-separated ports (documentation only)
//	contestant_observation  "legacy" (default) | "admin-only"
//
// Legacy scenarios that declare none of these keep every existing behavior.
// Entry-only scenarios hand out only the entry node's /32 in the WireGuard
// grant and hide every other node from contestant-facing API surfaces.
package scenario

import (
	"fmt"
	"net/netip"
	"strings"
)

// Visibility is the parsed contestant-visibility policy of one revision.
type Visibility struct {
	// Legacy is true when no contestant_view key was declared.
	Legacy bool
	// EntryOnly is true for contestant_view=entry-only.
	EntryOnly bool
	// EntryNodes are the declared contestant entry node names (lowercased).
	EntryNodes []string
	// AdminOnlyObservation is true for contestant_observation=admin-only.
	AdminOnlyObservation bool
}

// ParseVisibility reads the policy out of a revision's flat metadata map.
// Unknown view values are an error rather than a silent legacy fallback: a
// typo in the policy must stop the publish/grant path, not widen it.
func ParseVisibility(metadata map[string]string) (Visibility, error) {
	v := Visibility{Legacy: true}
	view, declared := metadata["contestant_view"]
	if !declared || view == "" || view == "legacy" {
		if declared && view == "" {
			return v, fmt.Errorf("scenario: empty contestant_view")
		}
		return v, nil
	}
	switch view {
	case "entry-only":
		v.Legacy = false
		v.EntryOnly = true
	default:
		return v, fmt.Errorf("scenario: unknown contestant_view %q", view)
	}

	raw := metadata["contestant_entry_nodes"]
	seen := map[string]bool{}
	for _, name := range strings.Split(raw, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		if seen[name] {
			return v, fmt.Errorf("scenario: duplicate entry node %q", name)
		}
		seen[name] = true
		v.EntryNodes = append(v.EntryNodes, name)
	}
	if len(v.EntryNodes) == 0 {
		return v, fmt.Errorf("scenario: entry-only view requires contestant_entry_nodes")
	}

	if obs, ok := metadata["contestant_observation"]; ok && obs != "" {
		switch obs {
		case "admin-only":
			v.AdminOnlyObservation = true
		case "legacy":
		default:
			return v, fmt.Errorf("scenario: unknown contestant_observation %q", obs)
		}
	}
	return v, nil
}

// EntryOnlyAddresses selects the entry nodes' addresses out of a topology's
// node list and returns them as IPv4 /32 prefixes for the access grant.
// A node counts as an entry only when both its name and address match; the
// returned list is empty (not a subnet) when nothing matches, which callers
// must treat as not-ready rather than widening.
func (v Visibility) EntryOnlyAddresses(nodes []NodeRef) []string {
	if !v.EntryOnly {
		return nil
	}
	allowed := map[string]bool{}
	for _, n := range v.EntryNodes {
		allowed[n] = true
	}
	out := make([]string, 0, len(v.EntryNodes))
	for _, node := range nodes {
		if !allowed[strings.ToLower(node.Name)] {
			continue
		}
		addr, err := netip.ParseAddr(strings.TrimSpace(node.Address))
		if err != nil || !addr.Is4() {
			continue
		}
		out = append(out, netip.PrefixFrom(addr, 32).String())
	}
	return out
}

// NodeRef is the minimal node projection the resolver needs; adapters map
// their own node types onto it.
type NodeRef struct {
	Name    string
	Address string
}

// IsEntry reports whether the named node is a declared contestant entry.
func (v Visibility) IsEntry(nodeName string) bool {
	if !v.EntryOnly {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(nodeName))
	for _, n := range v.EntryNodes {
		if n == name {
			return true
		}
	}
	return false
}
