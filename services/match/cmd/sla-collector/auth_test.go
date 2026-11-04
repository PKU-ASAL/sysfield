package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSysboxInventoryUsesBearerToken(t *testing.T) {
	t.Setenv("SYSBOX_API_TOKEN", "fixture-sysbox-token")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-sysbox-token" {
			w.WriteHeader(401)
			return
		}
		if r.URL.RawQuery != "" {
			t.Error("credential must not be in URL")
		}
		switch r.URL.Path {
		case "/v1/topologies":
			_, _ = w.Write([]byte(`{"topologies":[{"name":"cf-test"}]}`))
		case "/v1/topologies/cf-test":
			_, _ = w.Write([]byte(`{"status":{"nodes":[{"name":"app","address":"10.204.0.2"}]}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	names, err := fetchTopologies(server.URL)
	if err != nil || len(names) != 1 {
		t.Fatalf("topology inventory failed: %v", err)
	}
	nodes, err := fetchNodes(server.URL, names[0])
	if err != nil || nodes["app"] != "10.204.0.2" {
		t.Fatalf("node inventory failed: %v", err)
	}
}

func TestSysboxInventoryDoesNotFollowRedirects(t *testing.T) {
	t.Setenv("SYSBOX_API_TOKEN", "fixture-sysbox-token")
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("redirect destination was contacted")
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	if _, err := fetchTopologies(source.URL); err == nil {
		t.Fatal("redirect was not rejected")
	}
}
