package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

var linkValue = strings.Repeat("worker-a-link-", 4)

func populatedArchive(t *testing.T, topology string) string {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "observations", topology)
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, writeReplayFixture(filepath.Join(dir, "events-00000000000000000001.jsonl"),
		[]byte("{\"time\":\"2026-09-01T00:00:00Z\",\"process_exec\":{}}\n"), 0600))
	return base
}

// On a worker host the consumer has no control-plane service identity; it
// presents the worker's own link token to the control plane's ingest.
func TestWorkerConsumerRegistersReferencesWithItsLinkToken(t *testing.T) {
	base := populatedArchive(t, "cf-own-g0")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer "+linkValue, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"tenant_id":"match-1"}`))
	}))
	defer server.Close()
	registry := newTenantRegistry()
	require.NoError(t, registerReferences(context.Background(), base, server.URL, linkToken(linkValue), registry))
	tenant, ok := registry.get("cf-own-g0")
	require.True(t, ok)
	require.Equal(t, "match-1", tenant)
}

func TestWorkerConsumerAuthenticatesItsPushes(t *testing.T) {
	base := populatedArchive(t, "cf-own-g0")
	registry := newTenantRegistry()
	registry.set("cf-own-g0", "match-1")
	var authorization string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	replay := newReplay(base, server.URL, registry)
	replay.pushToken = linkToken(linkValue)
	require.NoError(t, replay.pass())
	require.Equal(t, "Bearer "+linkValue, authorization)
}

func TestConsumerNextToLokiSendsNoCredential(t *testing.T) {
	base := populatedArchive(t, "cf-own-g0")
	registry := newTenantRegistry()
	registry.set("cf-own-g0", "match-1")
	authorization := "unset"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	require.NoError(t, newReplay(base, server.URL, registry).pass())
	require.Equal(t, "", authorization)
}

func TestUpstreamCredentialFollowsTheDeploymentRole(t *testing.T) {
	file := filepath.Join(t.TempDir(), "identity")
	references, push, err := upstreamCredentials("", file)
	require.NoError(t, err)
	require.NotNil(t, references)
	require.Nil(t, push, "a consumer beside Loki must not send a credential to it")

	references, push, err = upstreamCredentials(linkValue, file)
	require.NoError(t, err)
	for _, credential := range []credential{references, push} {
		token, e := credential()
		require.NoError(t, e)
		require.Equal(t, linkValue, token)
	}
	_, _, err = upstreamCredentials("short", file)
	require.Error(t, err)
}
