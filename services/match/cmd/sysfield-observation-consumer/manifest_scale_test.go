package main

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReplayLoadsDurableManifestOncePerTopologyPerPass(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1, 1)
	defer w.Close()
	for i := 0; i < 64; i++ {
		require.NoError(t, w.Append("cf-scale", `{"process_exec":{}}`))
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	r := newReplay(base, server.URL)
	r.loadManifest = func(topology string) (observationarchive.Manifest, error) {
		calls++
		return observationarchive.Load(base, topology)
	}
	require.NoError(t, r.pass())
	require.Equal(t, 1, calls)
	require.Zero(t, r.pendingBytes.Load())
	require.NoError(t, w.Append("cf-scale", `{"process_exit":{}}`))
	require.NoError(t, r.pass())
	require.Equal(t, 2, calls, "next pass must refresh the durable watermark, not hide newly committed records")
}
