package httpapi

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"io"
	"testing"
)

func TestPackageFilesUseDisclosureAndMatchZIP(t *testing.T) {
	s, source, _ := scoringServer()
	s.campaigns.(*fakeStore).campaignDetail.Campaign.Disclosure = "low"
	s.scenarios.(*fakeScenarioReader).rev.Metadata = map[string]string{"task_low": "authorized task", "task_high": "private answer"}
	source.bundle.Task = "private answer"
	res := doRequest(t, s, "POST", "/v1/assignments/a/provision", "")
	require.Equal(t, 200, res.Code)
	var p packageResult
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &p))
	require.Contains(t, p.AgentsMarkdown, "authorized task")
	require.NotContains(t, p.AgentsMarkdown, "private answer")
	require.Equal(t, "authorized task", p.Task)
	raw, err := base64.StdEncoding.DecodeString(p.BundleZipBase64)
	require.NoError(t, err)
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	require.NoError(t, err)
	require.Len(t, z.File, 2)
	for _, f := range z.File {
		r, err := f.Open()
		require.NoError(t, err)
		content, err := io.ReadAll(r)
		r.Close()
		require.NoError(t, err)
		switch f.Name {
		case "AGENTS.md":
			require.Equal(t, p.AgentsMarkdown, string(content))
		case "wg0.conf":
			require.Equal(t, p.WireGuardConfig, string(content))
		default:
			t.Fatal(f.Name)
		}
	}
}

func TestPackageGetDoesNotProvision(t *testing.T) {
	s, source, _ := scoringServer()
	first := doRequest(t, s, "GET", "/v1/assignments/a/package", "")
	require.Equal(t, 409, first.Code)
	require.Empty(t, source.syncSpecs)
	generated := doRequest(t, s, "POST", "/v1/assignments/a/provision", "")
	require.Equal(t, 200, generated.Code)
	count := len(source.syncSpecs)
	for i := 0; i < 2; i++ {
		read := doRequest(t, s, "GET", "/v1/assignments/a/package", "")
		require.Equal(t, 200, read.Code)
		require.JSONEq(t, generated.Body.String(), read.Body.String())
	}
	require.Len(t, source.syncSpecs, count)
}
