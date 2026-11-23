package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// workerHost is a worker's archive served over the observation link, plus a
// gateway configured to read from it. The control plane has no local archive.
func workerHost(t *testing.T) (worker string, server *httptest.Server, gateway *httptest.Server, link *httptest.Server) {
	t.Helper()
	worker = t.TempDir()
	handler, err := observationlink.NewHandler(observationexportarchive.NewReader(worker), workerToken)
	require.NoError(t, err)
	link = httptest.NewServer(handler)
	t.Cleanup(link.Close)
	cfg := config{archiveRoot: t.TempDir()}
	reader, err := newLiveObservation(localArchive(cfg), []observationlink.Worker{
		{Name: "worker-a", URL: link.URL, Token: workerToken}})
	require.NoError(t, err)
	gateway, _, _ = exportHTTP(t, reader)
	return worker, link, gateway, link
}

func TestExportOfAnEnvironmentOnAWorkerKeepsTheFixedPrefixContract(t *testing.T) {
	worker, _, gateway, _ := workerHost(t)
	writer := observationarchive.NewWriter(worker, 64<<20, 1)
	defer writer.Close()
	topology, err := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, err)
	for start := 0; start < 6000; start += 200 {
		batch := []string{}
		for i := start; i < start+200; i++ {
			batch = append(batch, fmt.Sprintf(`{"time":"2026-10-08T00:00:00Z","n":%d,"padding":%q}`, i, strings.Repeat("x", 3000)))
		}
		require.NoError(t, writer.AppendBatch(topology, batch))
	}
	// Authorization is still decided by the control plane before any worker is asked.
	denied := exportRequest(t, gateway, "", "team-b")
	require.Equal(t, 403, denied.StatusCode)
	denied.Body.Close()

	first, trailer := exportFrames(t, exportRequest(t, gateway, "", "team-a"))
	require.False(t, trailer.Complete)
	require.NotEmpty(t, trailer.Cursor)
	// Written after the snapshot was taken: must not appear in this export.
	require.NoError(t, writer.Append(topology, `{"n":6000}`))
	seen := map[int]bool{}
	for _, n := range first {
		seen[n] = true
	}
	cursor := trailer.Cursor
	for !trailer.Complete {
		ids, next := exportFrames(t, exportRequest(t, gateway, cursor, "team-a", "sysfield-incremental"))
		for _, n := range ids {
			require.False(t, seen[n], "record %d delivered twice", n)
			seen[n] = true
		}
		require.Equal(t, trailer.Snapshot, next.Snapshot)
		trailer, cursor = next, next.Cursor
	}
	require.Len(t, seen, 6000)
	require.False(t, seen[6000])
	require.NotEmpty(t, trailer.Resume)
	ids, next := exportFrames(t, exportRequest(t, gateway, trailer.Resume, "team-a", "sysfield-incremental"))
	require.True(t, next.Complete)
	require.Equal(t, []int{6000}, ids)
}

func TestExportMatchesALocalReadOfTheSameArchiveByteForByte(t *testing.T) {
	worker, _, gateway, _ := workerHost(t)
	writer := observationarchive.NewWriter(worker, 64<<20, 1)
	defer writer.Close()
	topology, err := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, err)
	require.NoError(t, writer.AppendBatch(topology, []string{`{"n": 1,  "html":"<b>&</b>"}`, `{"n":2,"text":"éé"}`}))
	local, _, _ := exportHTTP(t, observationexportarchive.NewReader(worker))
	body := func(server *httptest.Server) string {
		response := exportRequest(t, server, "", "team-a")
		defer response.Body.Close()
		return readAll(t, response)
	}
	require.Equal(t, body(local), body(gateway))
}

func TestUnreachableWorkerIsAnErrorWithoutACheckpoint(t *testing.T) {
	_, _, gateway, link := workerHost(t)
	link.Close()
	response := exportRequest(t, gateway, "", "team-a")
	defer response.Body.Close()
	require.Equal(t, 503, response.StatusCode)
	require.NotContains(t, readAll(t, response), "checkpoint")
}

func TestEnvironmentNoHostHasArchivedIsNotCaptured(t *testing.T) {
	_, _, gateway, _ := workerHost(t)
	response := exportRequest(t, gateway, "", "team-a")
	defer response.Body.Close()
	require.Equal(t, 404, response.StatusCode)
}

func readAll(t *testing.T, response *http.Response) string {
	t.Helper()
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return string(body)
}
