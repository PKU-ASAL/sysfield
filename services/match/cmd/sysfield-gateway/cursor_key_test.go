package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationexportarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

var testCursorKey = bytes.Repeat([]byte{0x42}, 32)

func TestCursorKeyIsDerivedFromTheMasterKeyAndStableAcrossCalls(t *testing.T) {
	master := []byte(strings.Repeat("m", 32))
	first, err := deriveCursorKey(master)
	require.NoError(t, err)
	second, err := deriveCursorKey(master)
	require.NoError(t, err)
	require.Equal(t, first, second, "a restart must derive the same key")
	require.Len(t, first, 32)
	require.NotEqual(t, master, first, "the master key itself must never be the signing key")
	other, err := deriveCursorKey([]byte(strings.Repeat("n", 32)))
	require.NoError(t, err)
	require.NotEqual(t, first, other, "another master key must expire the cursors")
}

func TestCursorKeyRefusesAShortMasterKey(t *testing.T) {
	for _, master := range [][]byte{nil, []byte("short"), []byte(strings.Repeat("m", 31))} {
		_, err := deriveCursorKey(master)
		require.Error(t, err)
		require.Contains(t, err.Error(), "SYSFIELD_MASTER_KEY")
	}
}

func TestGatewayRefusesToStartWithoutAMasterKeyInsteadOfSigningWithARandomOne(t *testing.T) {
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	t.Setenv("SYSFIELD_MASTER_KEY", "")
	_, err := loadConfig()
	require.Error(t, err)
	t.Setenv("SYSFIELD_MASTER_KEY", "too short")
	_, err = loadConfig()
	require.Error(t, err)
	t.Setenv("SYSFIELD_MASTER_KEY", strings.Repeat("m", 32))
	cfg, err := loadConfig()
	require.NoError(t, err)
	want, _ := deriveCursorKey([]byte(strings.Repeat("m", 32)))
	require.Equal(t, want, cfg.cursorKey)
}

func TestHandlerRefusesAMissingOrShortCursorKey(t *testing.T) {
	for _, key := range [][]byte{nil, []byte("short")} {
		_, err := newHandler(authentication.Authenticator{}, &exportMutableAssignment{}, "http://unused", "", key)
		require.Error(t, err)
	}
}

// restartedExport serves the same archive from a handler built with the given key, as a process restart would.
func restartedExport(t *testing.T, reader observationexport.Reader, key []byte) *httptest.Server {
	t.Helper()
	handler, err := newHandler(authentication.Authenticator{Sessions: fakeSessions{}}, &exportMutableAssignment{}, "http://unused", "", key, reader)
	require.NoError(t, err)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func twoPageArchive(t *testing.T) observationexport.Reader {
	t.Helper()
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 64<<20, 1)
	t.Cleanup(func() { writer.Close() })
	topology, err := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	require.NoError(t, err)
	for start := 0; start < 3000; start += 200 {
		batch := []string{}
		for i := start; i < start+200; i++ {
			batch = append(batch, `{"time":"2026-10-08T00:00:00Z","n":`+itoa(i)+`,"padding":"`+strings.Repeat("x", 3000)+`"}`)
		}
		require.NoError(t, writer.AppendBatch(topology, batch))
	}
	return observationexportarchive.NewReader(base)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestAnExportCursorSurvivesAGatewayRestartAndExpiresWithAnotherKey(t *testing.T) {
	reader := twoPageArchive(t)
	before := restartedExport(t, reader, testCursorKey)
	_, trailer := exportFrames(t, exportRequest(t, before, "", "team-a"))
	require.False(t, trailer.Complete)
	require.NotEmpty(t, trailer.Cursor)

	after := restartedExport(t, reader, testCursorKey)
	ids, next := exportFrames(t, exportRequest(t, after, trailer.Cursor, "team-a", "sysfield-incremental"))
	require.NotEmpty(t, ids, "a cursor issued before a restart must still continue the same snapshot")
	require.Equal(t, trailer.Snapshot, next.Snapshot)

	rotated := restartedExport(t, reader, bytes.Repeat([]byte{0x43}, 32))
	response := exportRequest(t, rotated, trailer.Cursor, "team-a")
	defer response.Body.Close()
	require.Equal(t, http.StatusGone, response.StatusCode)
	body, _ := io.ReadAll(response.Body)
	require.JSONEq(t, `{"error":"cursor_expired"}`, string(body))
}

func TestMalformedExportCursorsAreExpiredButAScopeMismatchWithAValidSignatureIsStill400(t *testing.T) {
	reader := twoPageArchive(t)
	server := restartedExport(t, reader, testCursorKey)
	_, trailer := exportFrames(t, exportRequest(t, server, "", "team-a"))
	for name, token := range map[string]string{
		"signature changed": trailer.Cursor + "x",
		"no signature":      strings.SplitN(trailer.Cursor, ".", 2)[0],
		"three parts":       trailer.Cursor + ".extra",
		"not base64":        "%%%.%%%",
		"oversized":         strings.Repeat("a", 5000),
	} {
		response := exportRequest(t, server, url.QueryEscape(token), "team-a")
		require.Equal(t, http.StatusGone, response.StatusCode, name)
		response.Body.Close()
	}

	signer := &handler{cursorKey: testCursorKey}
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	valid := exportCursor{Kind: "archive-export-v1", Assignment: "asg-1", Topology: topology, Generation: 0, Snapshot: trailerSnapshot(trailer), Position: observationexport.Position{}}
	for name, cursor := range map[string]exportCursor{
		"another assignment": {Kind: valid.Kind, Assignment: "asg-other", Topology: valid.Topology, Generation: 0, Snapshot: valid.Snapshot},
		"another topology":   {Kind: valid.Kind, Assignment: valid.Assignment, Topology: "cf-other", Generation: 0, Snapshot: valid.Snapshot},
		"another generation": {Kind: valid.Kind, Assignment: valid.Assignment, Topology: valid.Topology, Generation: 3, Snapshot: valid.Snapshot},
		"unknown kind":       {Kind: "nonsense", Assignment: valid.Assignment, Topology: valid.Topology, Generation: 0, Snapshot: valid.Snapshot},
	} {
		response := exportRequest(t, server, signer.signExport(cursor), "team-a")
		require.Equal(t, http.StatusBadRequest, response.StatusCode, name+": a caller bug must not look like an expired cursor")
		response.Body.Close()
	}
}

func trailerSnapshot(trailer exportFrame) observationexport.Snapshot { return trailer.Snapshot }
