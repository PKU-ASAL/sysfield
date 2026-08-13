package contract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSysboxGuestExecutionPublicSchemaHasNoProviderIdentity(t *testing.T) {
	for _, raw := range []string{
		`{"id":"exec-1","version":1,"topology":"lab","node":"web","status":"queued","created_at":"2026-08-13T00:00:00Z"}`,
		`{"id":"exec-1","version":2,"topology":"lab","node":"web","status":"running","started_at":"2026-08-13T00:00:01Z"}`,
		`{"id":"exec-1","version":3,"topology":"lab","node":"web","status":"completed","result_class":"exit","result":{"exit_code":7,"stdout":"b3V0","stderr":"ZXJy","encoding":"base64"}}`,
	} {
		var object map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &object))
		for _, forbidden := range []string{"container_id", "vm_uuid", "vsock_cid", "provider_handle", "host_path", "agent_id", "execution_request"} {
			require.NotContains(t, object, forbidden)
		}
	}
}

func TestSysboxGuestFileWireContract(t *testing.T) {
	payload := []byte{0, 1, 2}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "/v1/topologies/lab/nodes/web/files", r.URL.Path)
		require.Equal(t, "/opt/challenge/flag", r.URL.Query().Get("path"))
		require.Equal(t, "0400", r.URL.Query().Get("mode"))
		require.Equal(t, "ae4b3280e56e2faf83f414a6e3dabe9d5fbe18976544c05fed121accb85b53fc", r.Header.Get("X-Content-SHA256"))
		got, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.Equal(t, payload, got)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"file-1","status":"queued"}`))
	}))
	defer server.Close()
	src := filepath.Join(t.TempDir(), "payload")
	require.NoError(t, os.WriteFile(src, payload, 0o600))
	result, err := contractPut(context.Background(), server.URL, "lab", "web", src, "/opt/challenge/flag", "0400")
	require.NoError(t, err)
	require.Equal(t, "file-1", result.ID)
}

type contractFileResult struct{ ID, Status string }

func contractPut(ctx context.Context, base, topology, node, src, dst, mode string) (contractFileResult, error) {
	var out contractFileResult
	data, err := os.ReadFile(src)
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(data)
	u := base + "/v1/topologies/" + url.PathEscape(topology) + "/nodes/" + url.PathEscape(node) + "/files?path=" + url.QueryEscape(dst) + "&mode=" + url.QueryEscape(mode)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u, bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	req.Header.Set("X-Content-SHA256", hex.EncodeToString(sum[:]))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(resp.Body).Decode(&out)
	return out, err
}
