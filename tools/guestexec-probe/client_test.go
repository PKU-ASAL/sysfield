package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestClientExecUsesBearerEscapesPathAndReturnsNonZeroResult(t *testing.T) {
	requests := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodPost:
			require.Equal(t, "/v1/topologies/lab%2Fblue/nodes/web%20one/executions", r.URL.EscapedPath())
			requests++
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(execution{ID: "exec-1", Status: "queued"})
		case r.Method == http.MethodGet:
			requests++
			json.NewEncoder(w).Encode(execution{ID: "exec-1", Status: "completed", Result: executionResult{ExitCode: 7, Stdout: "b2sK", Encoding: "base64"}})
		}
	}))
	defer ts.Close()
	c := newClient(ts.URL, "secret", ts.Client())
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := c.exec(ctx, "lab/blue", "web one", []string{"false"}, 3*time.Second)
	require.NoError(t, err)
	require.Equal(t, 7, got.Result.ExitCode)
	require.Equal(t, []byte("ok\n"), got.stdout())
	require.Equal(t, 2, requests)
}

func TestClientExecCancelsRemoteOnContextCancellation(t *testing.T) {
	cancelled := make(chan struct{}, 1)
	polled := make(chan struct{}, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/lab/nodes/web/executions":
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(execution{ID: "exec-1", Status: "queued"})
		case r.Method == http.MethodGet:
			polled <- struct{}{}
			json.NewEncoder(w).Encode(execution{ID: "exec-1", Status: "running"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/executions/exec-1/cancel":
			cancelled <- struct{}{}
			w.WriteHeader(http.StatusAccepted)
			json.NewEncoder(w).Encode(execution{ID: "exec-1", Status: "cancelled"})
		}
	}))
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-polled; cancel() }()
	_, err := newClient(ts.URL, "", ts.Client()).exec(ctx, "lab", "web", []string{"sleep", "10"}, time.Second)
	require.ErrorIs(t, err, context.Canceled)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("remote cancellation not requested")
	}
}

func TestClientPutTransfersDigestModeAndContent(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "tool")
	require.NoError(t, os.WriteFile(src, []byte{0, 1, 2}, 0o600))
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "/v1/topologies/lab/nodes/web/files", r.URL.Path)
		var req filePutRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		require.Equal(t, "/opt/tool", req.Path)
		require.Equal(t, "0700", req.Mode)
		require.Equal(t, "AAEC", req.Content)
		require.Len(t, req.SHA256, 64)
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(filePutResult{ID: "put-1", Status: "queued"})
	}))
	defer ts.Close()
	got, err := newClient(ts.URL, "secret", ts.Client()).put(context.Background(), "lab", "web", src, "/opt/tool", "0700")
	require.NoError(t, err)
	require.Equal(t, "put-1", got.ID)
}

func TestClientSanitizesAPIErrors(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "secret file bytes", http.StatusBadRequest)
	}))
	defer ts.Close()
	_, err := newClient(ts.URL, "token-value", ts.Client()).put(context.Background(), "lab", "web", filepath.Join(t.TempDir(), "missing"), "/x", "0600")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "token-value")
}
