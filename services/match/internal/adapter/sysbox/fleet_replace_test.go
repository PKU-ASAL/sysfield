package sysbox

import (
	"context"
	"sync"
	"testing"
)

func TestReplaceSwapsTheSetKeepsUnchangedClientsAndLeavesNoHalfState(t *testing.T) {
	a := Worker{Name: "worker-a", URL: "http://10.0.0.2:39876", Token: "t-a"}
	b := Worker{Name: "worker-b", URL: "http://10.0.0.3:39876", Token: "t-b"}
	fleet, err := NewFleet([]Worker{a})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := fleet.members()
	if err := fleet.Replace([]Worker{a, b}); err != nil {
		t.Fatal(err)
	}
	after, byName := fleet.members()
	if len(after) != 2 || byName["worker-b"] == nil {
		t.Fatalf("new worker missing: %v", fleet.Names())
	}
	if after[0].runtime != before[0].runtime {
		t.Fatal("an unchanged worker must keep its client")
	}
	changed := a
	changed.Token = "rotated"
	if err := fleet.Replace([]Worker{changed, b}); err != nil {
		t.Fatal(err)
	}
	now, _ := fleet.members()
	if now[0].runtime == before[0].runtime {
		t.Fatal("a changed token needs a new client")
	}
	for name, bad := range map[string][]Worker{"empty": nil, "bad url": {{Name: "worker-x", URL: "ftp://x", Token: "t"}},
		"duplicate": {a, a}, "bad name": {{Name: "no good", URL: "http://10.0.0.9:1", Token: "t"}}} {
		if err := fleet.Replace(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := fleet.Names(); len(got) != 2 || got[0] != "worker-a" {
		t.Fatalf("a refused replacement must change nothing: %v", got)
	}
}

func TestReplaceWhileOperationsRunIsRaceFree(t *testing.T) {
	a := Worker{Name: "worker-a", URL: "http://127.0.0.1:1", Token: "t-a"}
	b := Worker{Name: "worker-b", URL: "http://127.0.0.1:2", Token: "t-b"}
	fleet, err := NewFleet([]Worker{a})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	stop := make(chan struct{})
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					fleet.Names()
					fleet.Workers(context.Background())
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		set := []Worker{a}
		if i%2 == 0 {
			set = []Worker{a, b}
		}
		if err := fleet.Replace(set); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
}
