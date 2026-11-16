package main

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestReferenceRetriesIndependentlyAndReregistersAfterDatabaseRestore(t *testing.T) {
	base := t.TempDir()
	token := filepath.Join(base, "identity")
	require.NoError(t, serviceidentity.Ensure(token))
	secret, _ := serviceidentity.Read(token)
	dir := filepath.Join(base, "observations", "cf-test-g0")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "events-1.jsonl"), []byte("{}\n"), 0600))
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer "+secret, r.Header.Get("Authorization"))
		require.Equal(t, "/v1/observations/references", r.URL.Path)
		calls++
		if calls == 1 {
			w.WriteHeader(503)
		} else {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"tenant_id":"match-group-test"}`))
		}
	}))
	defer server.Close()
	require.Error(t, registerReferences(context.Background(), base, server.URL, identityFile(token)))
	require.NoError(t, registerReferences(context.Background(), base, server.URL, identityFile(token)))
	require.NoError(t, registerReferences(context.Background(), base, server.URL, identityFile(token)))
	require.Equal(t, 3, calls)
}

func TestReferenceFailureDoesNotPreventLaterTopology(t *testing.T) {
	base := t.TempDir()
	token := filepath.Join(base, "identity")
	require.NoError(t, serviceidentity.Ensure(token))
	for _, name := range []string{"cf-a-g0", "cf-z-g0"} {
		dir := filepath.Join(base, "observations", name)
		require.NoError(t, os.MkdirAll(dir, 0700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "events-1.jsonl"), []byte("{}\n"), 0600))
	}
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Topology string }
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		seen = append(seen, body.Topology)
		if body.Topology == "cf-a-g0" {
			w.WriteHeader(500)
		} else {
			_, _ = w.Write([]byte(`{"tenant_id":"match-group-test"}`))
		}
	}))
	defer server.Close()
	require.Error(t, registerReferences(context.Background(), base, server.URL, identityFile(token)))
	require.Equal(t, []string{"cf-a-g0", "cf-z-g0"}, seen)
}
