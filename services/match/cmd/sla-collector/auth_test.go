package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
)

func identityFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sampler")
	if err := serviceidentity.Ensure(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYSFIELD_INTERNAL_TOKEN_FILE", path)
	return path
}

func TestTargetsAreReadWithTheServiceIdentityAndNeverFromTheQueryString(t *testing.T) {
	path := identityFile(t)
	token, _ := serviceidentity.Read(path)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(401)
			return
		}
		if r.URL.RawQuery != "" || r.URL.Path != "/v1/sla-targets" {
			t.Errorf("unexpected request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"workers":[{"worker":"worker-a","topologies":[{"name":"cf-x-g0","nodes":{"app":"10.204.0.2"}}]},{"worker":"worker-b","error":"down","topologies":[]}]}`))
	}))
	defer server.Close()
	workers, err := fetchTargets(context.Background(), server.URL)
	if err != nil || len(workers) != 2 || workers[0].Topologies[0].Nodes["app"] != "10.204.0.2" || workers[1].Error != "down" {
		t.Fatalf("targets: %v %v", workers, err)
	}
}

func TestTargetsRequestDoesNotFollowRedirectsAndRefusesFailures(t *testing.T) {
	identityFile(t)
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect destination was contacted")
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	if _, err := fetchTargets(context.Background(), source.URL); err == nil {
		t.Fatal("redirect was not rejected")
	}
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer failing.Close()
	if _, err := fetchTargets(context.Background(), failing.URL); err == nil {
		t.Fatal("a failing control plane must not look like an empty fleet")
	}
}
