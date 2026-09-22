package main

import "testing"

func TestWorkingSet(t *testing.T) {
	var s stats
	s.Memory.Usage = 100
	s.Memory.Stats = map[string]uint64{"inactive_file": 25}
	if workingSet(s) != 75 {
		t.Fatal("wrong cgroup v2 working set")
	}
	s.Memory.Stats = map[string]uint64{"total_inactive_file": 30}
	if workingSet(s) != 70 {
		t.Fatal("wrong cgroup v1 working set")
	}
	s.Memory.Stats["inactive_file"] = 200
	if workingSet(s) != 100 {
		t.Fatal("underflow")
	}
}
func TestRejectNonContainerIdentity(t *testing.T) {
	for _, id := range []string{"web", "../info", "abc"} {
		if containerID.MatchString(id) {
			t.Fatal(id)
		}
	}
}
