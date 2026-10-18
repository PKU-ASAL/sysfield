// Package scenario parses the explicit contestant visibility policy declared by
// a scenario revision.
//
// metadata.yaml carries contestant_view ("full" or "entry-only"), an optional
// comma-separated contestant_entry_nodes list for entry-only views, and
// contestant_observation ("assignment" or "admin-only"). Missing or unknown
// values are invalid; callers must not silently widen a malformed policy.
package scenario

import (
	"fmt"
	"net/netip"
	"strings"
)

// Visibility is the parsed contestant-visibility policy of one revision.
type Visibility struct {
	// Full preserves the complete Assignment network and topology view.
	Full bool
	// EntryOnly is true for contestant_view=entry-only.
	EntryOnly bool
	// EntryNodes are the declared contestant entry node names (lowercased).
	EntryNodes []string
	// AdminOnlyObservation is true for contestant_observation=admin-only.
	AdminOnlyObservation bool
}

// ParseVisibility reads and validates the explicit policy in a revision's flat
// metadata map. A malformed policy is an error rather than a silent fallback.
func ParseVisibility(metadata map[string]string) (Visibility, error) {
	var v Visibility
	view, declared := metadata["contestant_view"]
	if !declared || strings.TrimSpace(view) == "" {
		return v, fmt.Errorf("scenario: contestant_view is required")
	}
	switch view {
	case "full":
		v.Full = true
	case "entry-only":
		v.EntryOnly = true
	default:
		return v, fmt.Errorf("scenario: unknown contestant_view %q", view)
	}

	if v.EntryOnly {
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
	}

	obs, declared := metadata["contestant_observation"]
	if !declared || strings.TrimSpace(obs) == "" {
		return v, fmt.Errorf("scenario: contestant_observation is required")
	}
	switch obs {
	case "assignment":
	case "admin-only":
		v.AdminOnlyObservation = true
	default:
		return v, fmt.Errorf("scenario: unknown contestant_observation %q", obs)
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
