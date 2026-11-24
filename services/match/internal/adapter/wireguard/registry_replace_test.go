package wireguard

import (
	"strings"
	"sync"
	"testing"
)

func registryJSON(workers ...string) string {
	parts := []string{}
	for _, w := range workers {
		parts = append(parts, `"`+w+`":{"id":"gateway-`+w+`","url":"http://10.0.0.2:39881","control_token":"`+strings.Repeat("c", 40)+w+`"}`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func TestReplaceSwapsTheMapAndARefusedReplacementChangesNothing(t *testing.T) {
	r, err := NewRegistry(registryJSON("worker-a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.ForWorker("worker-b"); err == nil {
		t.Fatal("not registered yet")
	}
	two := strings.Replace(registryJSON("worker-a", "worker-b"), "10.0.0.2:39881\",\"control_token\":\""+strings.Repeat("c", 40)+"worker-b", "10.0.0.3:39881\",\"control_token\":\""+strings.Repeat("c", 40)+"worker-b", 1)
	if err := r.Replace(two); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ForWorker("worker-b"); err != nil {
		t.Fatal(err)
	}
	if err := r.Replace(`{"worker-a":{"id":"x","url":"ftp://bad","control_token":"short"}}`); err == nil {
		t.Fatal("an invalid map was accepted")
	}
	if _, err := r.ForWorker("worker-b"); err != nil {
		t.Fatal("a refused replacement must keep the previous map")
	}
}

func TestReplaceWhileResolvingIsRaceFree(t *testing.T) {
	r, _ := NewRegistry(registryJSON("worker-a"), nil)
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
					r.ForWorker("worker-a")
					r.ForLease("gateway-worker-a", "http://10.0.0.2:39881")
				}
			}
		}()
	}
	for i := 0; i < 200; i++ {
		if err := r.Replace(registryJSON("worker-a")); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
}
