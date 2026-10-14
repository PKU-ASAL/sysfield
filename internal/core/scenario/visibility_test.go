package scenario

import (
	"reflect"
	"testing"
)

func TestParseVisibilityLegacy(t *testing.T) {
	v, err := ParseVisibility(map[string]string{})
	if err != nil || !v.Legacy || v.EntryOnly {
		t.Fatalf("default must be legacy: %+v err=%v", v, err)
	}
}

func TestParseVisibilityEntryOnly(t *testing.T) {
	v, err := ParseVisibility(map[string]string{
		"contestant_view":        "entry-only",
		"contestant_entry_nodes": "edge",
		"contestant_entry_ports": "80",
		"contestant_observation": "admin-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	if v.Legacy || !v.EntryOnly || !v.AdminOnlyObservation {
		t.Fatalf("bad policy: %+v", v)
	}
	if !reflect.DeepEqual(v.EntryNodes, []string{"edge"}) {
		t.Fatalf("entry nodes: %v", v.EntryNodes)
	}
}

func TestParseVisibilityRejects(t *testing.T) {
	cases := []map[string]string{
		{"contestant_view": "entry-only"},                                        // no entry nodes
		{"contestant_view": "entry-only", "contestant_entry_nodes": "edge,EDGE"}, // duplicate
		{"contestant_view": "wide-open"},                                         // unknown view
		{"contestant_view": ""},                                                  // empty view
		{"contestant_view": "entry-only", "contestant_entry_nodes": "edge", "contestant_observation": "everyone"},
	}
	for _, c := range cases {
		if _, err := ParseVisibility(c); err == nil {
			t.Fatalf("expected error for %v", c)
		}
	}
}

func TestEntryOnlyAddresses(t *testing.T) {
	v, _ := ParseVisibility(map[string]string{
		"contestant_view":        "entry-only",
		"contestant_entry_nodes": "edge",
	})
	nodes := []NodeRef{
		{Name: "edge", Address: "10.204.16.10"},
		{Name: "portal", Address: "10.204.16.20"},
		{Name: "edge6", Address: "fd00::1"}, // not IPv4
	}
	got := v.EntryOnlyAddresses(nodes)
	if !reflect.DeepEqual(got, []string{"10.204.16.10/32"}) {
		t.Fatalf("got %v", got)
	}
	// no match → empty, never a subnet
	if got := v.EntryOnlyAddresses([]NodeRef{{Name: "portal", Address: "10.0.0.1"}}); len(got) != 0 {
		t.Fatalf("expected empty, got %v", got)
	}
}
