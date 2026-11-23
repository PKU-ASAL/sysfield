package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/stretchr/testify/require"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

type exportMutableAssignment struct {
	mu         sync.Mutex
	generation int
}

func (r *exportMutableAssignment) GetAssignment(context.Context, string) (assignmentquery.Assignment, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return assignmentquery.Assignment{Release: release.Evaluate(release.Auto, true, nil), Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9", Generation: r.generation}}, nil
}

func (*exportMutableAssignment) ListMatches(context.Context, string) ([]matches.Match, error) {
	return []matches.Match{{ID: campaign.DeriveOffensiveMatchID("campaign-1", "red-team"), RedTeamID: "red-team", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "asg-1"}}}}, nil
}
func exportHTTP(t *testing.T, reader observationexport.Reader) (*httptest.Server, *exportMutableAssignment, http.Handler) {
	t.Helper()
	assignments := &exportMutableAssignment{}
	handler, e := newHandler(authentication.Authenticator{Sessions: fakeSessions{}}, assignments, "http://unused", "", testCursorKey, reader)
	require.NoError(t, e)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, assignments, handler
}
func exportRequest(t *testing.T, server *httptest.Server, cursor, team string, preference ...string) *http.Response {
	t.Helper()
	url := server.URL + "/v1/assignments/asg-1/observations/export"
	if cursor != "" {
		url += "?cursor=" + cursor
	}
	request, e := http.NewRequest("GET", url, nil)
	require.NoError(t, e)
	if len(preference) != 0 {
		request.Header.Set("Prefer", preference[0])
	}
	request.AddCookie(&http.Cookie{Name: "sysfield_session", Value: "campaign-1/" + team})
	response, e := server.Client().Do(request)
	require.NoError(t, e)
	return response
}

type exportFrame struct {
	Type     string                     `json:"type"`
	Complete bool                       `json:"complete"`
	Cursor   string                     `json:"next_cursor"`
	Resume   string                     `json:"resume_cursor"`
	Count    int                        `json:"count"`
	Snapshot observationexport.Snapshot `json:"snapshot"`
	Event    struct {
		N int `json:"n"`
	} `json:"event"`
}

func exportFrames(t *testing.T, response *http.Response) ([]int, exportFrame) {
	t.Helper()
	defer response.Body.Close()
	require.Equal(t, 200, response.StatusCode)
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 4096), 70<<20)
	ids := []int{}
	var trailer exportFrame
	for scanner.Scan() {
		var frame exportFrame
		require.NoError(t, json.Unmarshal(scanner.Bytes(), &frame))
		require.Empty(t, trailer.Type, "checkpoint must be last")
		if frame.Type == "event" {
			ids = append(ids, frame.Event.N)
		} else {
			require.Equal(t, "checkpoint", frame.Type)
			trailer = frame
		}
	}
	require.NoError(t, scanner.Err())
	require.Equal(t, "checkpoint", trailer.Type)
	require.Equal(t, len(ids), trailer.Count)
	return ids, trailer
}
func TestArchiveExportHTTPFixedPrefixAcrossLargeSameTimestampChunks(t *testing.T) {
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 64<<20, 1)
	defer writer.Close()
	topology, e := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, e)
	for start := 0; start < 6000; start += 200 {
		batch := []string{}
		for i := start; i < start+200; i++ {
			batch = append(batch, fmt.Sprintf(`{"time":"2026-10-08T00:00:00Z","n":%d,"padding":%q}`, i, strings.Repeat("x", 3000)))
		}
		require.NoError(t, writer.AppendBatch(topology, batch))
	}
	server, assignments, _ := exportHTTP(t, observationexportarchive.NewReader(base))
	denied := exportRequest(t, server, "", "team-b")
	require.Equal(t, 403, denied.StatusCode)
	denied.Body.Close()
	first, trailer := exportFrames(t, exportRequest(t, server, "", "team-a"))
	require.False(t, trailer.Complete)
	require.NotEmpty(t, trailer.Cursor)
	again, replayed := exportFrames(t, exportRequest(t, server, "", "team-a"))
	require.Equal(t, first, again)
	require.Equal(t, trailer.Snapshot, replayed.Snapshot)
	require.NoError(t, writer.Append(topology, `{"n":6000}`))
	seen := map[int]bool{}
	for _, n := range first {
		seen[n] = true
	}
	cursor := trailer.Cursor
	for !trailer.Complete {
		ids, next := exportFrames(t, exportRequest(t, server, cursor, "team-a", "sysfield-incremental"))
		for _, n := range ids {
			require.False(t, seen[n])
			seen[n] = true
		}
		require.Equal(t, trailer.Snapshot, next.Snapshot)
		trailer = next
		cursor = next.Cursor
	}
	require.Len(t, seen, 6000)
	require.False(t, seen[6000])
	require.NotEmpty(t, trailer.Resume)
	delta, advanced := exportFrames(t, exportRequest(t, server, trailer.Resume, "team-a", "sysfield-incremental"))
	require.Equal(t, []int{6000}, delta)
	require.True(t, advanced.Complete)
	empty, unchanged := exportFrames(t, exportRequest(t, server, advanced.Resume, "team-a", "sysfield-incremental"))
	require.Empty(t, empty)
	require.Equal(t, advanced.Resume, unchanged.Resume)
	bad := exportRequest(t, server, replayed.Cursor+"x", "team-a")
	require.Equal(t, 410, bad.StatusCode, "a changed signature is an expired cursor, not a mismatched one")
	bad.Body.Close()
	assignments.mu.Lock()
	assignments.generation++
	assignments.mu.Unlock()
	bad = exportRequest(t, server, replayed.Cursor, "team-a")
	require.Equal(t, 400, bad.StatusCode)
	bad.Body.Close()
}
func TestArchiveExportHTTPSingleLargeRecordIsOwnChunk(t *testing.T) {
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 64<<20, 1)
	defer writer.Close()
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, writer.Append(topology, fmt.Sprintf(`{"n":1,"padding":%q}`, strings.Repeat("x", 9<<20))))
	require.NoError(t, writer.Append(topology, `{"n":2}`))
	server, _, _ := exportHTTP(t, observationexportarchive.NewReader(base))
	ids, trailer := exportFrames(t, exportRequest(t, server, "", "team-a"))
	require.Equal(t, []int{1}, ids)
	require.False(t, trailer.Complete)
	ids, trailer = exportFrames(t, exportRequest(t, server, trailer.Cursor, "team-a"))
	require.Equal(t, []int{2}, ids)
	require.True(t, trailer.Complete)
}

type failingExportReader struct{}
type failingExportStream struct{ exportTestStream }

func (failingExportReader) Open(context.Context, string, *observationexport.Snapshot, observationexport.Position) (observationexport.Stream, error) {
	return &failingExportStream{}, nil
}
func (s *failingExportStream) Next(ctx context.Context) (observationexport.Record, error) {
	if s.done {
		return observationexport.Record{}, errors.New("disk read failed")
	}
	return s.exportTestStream.Next(ctx)
}

type failedExportWriter struct {
	*httptest.ResponseRecorder
	writes int
}

func (w *failedExportWriter) Write(data []byte) (int, error) {
	w.writes++
	if w.writes > 1 {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseRecorder.Write(data)
}
func TestArchiveExportFailuresNeverEmitCheckpoint(t *testing.T) {
	server, _, handler := exportHTTP(t, failingExportReader{})
	response := exportRequest(t, server, "", "team-a")
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	require.NoError(t, e)
	require.Contains(t, string(body), `"type":"event"`)
	require.NotContains(t, string(body), `"checkpoint"`)
	request := httptest.NewRequest("GET", "/v1/assignments/asg-1/observations/export", nil)
	request.AddCookie(&http.Cookie{Name: "sysfield_session", Value: "campaign-1/team-a"})
	writer := &failedExportWriter{ResponseRecorder: httptest.NewRecorder()}
	handler.ServeHTTP(writer, request)
	require.NotContains(t, writer.Body.String(), `"checkpoint"`)
}

func TestArchiveExportOver64MiBRecordHasNoCheckpoint(t *testing.T) {
	base := t.TempDir()
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	dir := filepath.Join(base, "observations", topology)
	require.NoError(t, os.MkdirAll(dir, 0700))
	name := "events-00000000000000000001.jsonl"
	file, e := os.Create(filepath.Join(dir, name))
	require.NoError(t, e)
	_, e = io.WriteString(file, `{"event_id":"large","padding":"`)
	require.NoError(t, e)
	block := strings.Repeat("x", 1<<20)
	for range 64 {
		_, e = io.WriteString(file, block)
		require.NoError(t, e)
	}
	_, e = io.WriteString(file, "\"}\n")
	require.NoError(t, e)
	info, e := file.Stat()
	require.NoError(t, e)
	require.NoError(t, file.Close())
	manifest := fmt.Sprintf(`{"version":1,"segments":[{"sequence":1,"file":%q,"bytes":%d}]}`, name, info.Size())
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(manifest), 0600))
	server, _, _ := exportHTTP(t, observationexportarchive.NewReader(base))
	response := exportRequest(t, server, "", "team-a")
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	require.NoError(t, e)
	require.NotContains(t, string(body), `"checkpoint"`)
}
