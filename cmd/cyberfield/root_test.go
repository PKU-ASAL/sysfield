package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSandboxCommandsUseAPI(t *testing.T) {
	client := &http.Client{Transport: clientFunc(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/v1/sandboxes", r.URL.Path)
		return response(200, `{"sandboxes":[{"id":"box-b","state":"pending"},{"id":"box-a","state":"ready"}]}`), nil
	})}
	var out strings.Builder
	err := executeWithClient([]string{"--api", "http://api", "sandbox", "list"}, &out, client)
	require.NoError(t, err)
	require.Equal(t, "box-a\tready\nbox-b\tpending\n", out.String())
}

func TestAdminTokenEnvironmentAuthenticatesJSONAndRawRequests(t *testing.T) {
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus-easy\nprovider: sysbox\nsource: topology.hcl\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("topology-content"), 0o600))
	requests := 0
	client := &http.Client{Transport: clientFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "Bearer admin-secret", r.Header.Get("Authorization"))
		require.NotContains(t, r.URL.RawQuery, "admin-secret")
		if r.URL.Path == "/v1/sandboxes" {
			return response(http.StatusOK, `{"sandboxes":[]}`), nil
		}
		require.Equal(t, "/v1/scenarios/campus-easy/revisions/bundle", r.URL.Path)
		return response(http.StatusCreated, `{"id":"campus-rev"}`), nil
	})}

	require.NoError(t, executeWithClient([]string{"--api", "http://api", "sandbox", "list"}, &strings.Builder{}, client))
	require.NoError(t, executeWithClient([]string{"--api", "http://api", "scenario", "publish", dir}, &strings.Builder{}, client))
	require.Equal(t, 2, requests)
}

func TestScenarioPublishReadsManifestAndCallsAPI(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus-easy\nprovider: sysbox\nsource: topology.hcl\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("topology-content"), 0o600))
	client := &http.Client{Transport: clientFunc(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/v1/scenarios/campus-easy/revisions/bundle", r.URL.Path)
		require.Equal(t, "application/gzip", r.Header.Get("Content-Type"))
		return response(http.StatusCreated, `{"id":"campus-rev","scenario_id":"campus-easy","provider":"sysbox","source":"topology.hcl","digest":"abc"}`), nil
	})}
	var out strings.Builder
	require.NoError(t, executeWithClient([]string{"--api", "http://api", "scenario", "publish", dir}, &out, client))
	require.Equal(t, "campus-rev\n", out.String())
}

func TestScenarioResolveReadsManifestAndCallsOnlyResolveAPI(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus-easy\nprovider: sysbox\nsource: topology.hcl\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("topology-content"), 0o600))
	client := &http.Client{Transport: clientFunc(func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "/v1/scenarios/campus-easy/revisions/bundle/resolve", r.URL.Path)
		require.Equal(t, "application/gzip", r.Header.Get("Content-Type"))
		return response(http.StatusOK, `{"id":"campus-rev","exists":false}`), nil
	})}
	var out strings.Builder
	require.NoError(t, executeWithClient([]string{"--api", "http://api", "scenario", "resolve", dir}, &out, client))
	require.Equal(t, "campus-rev\n", out.String())
}

func TestCLIReportsAPIError(t *testing.T) {
	client := &http.Client{Transport: clientFunc(func(*http.Request) (*http.Response, error) {
		return response(http.StatusBadRequest, `{"code":"invalid_request","message":"bad instances","details":null}`), nil
	})}
	err := executeWithClient([]string{"--api", "http://api", "scenario", "prepare", "rev", "--instances", "2"}, &strings.Builder{}, client)
	require.ErrorContains(t, err, "bad instances")
}

func TestCLIRejectsOversizedAndTrailingResponses(t *testing.T) {
	for name, body := range map[string]string{
		"oversized": strings.Repeat("x", (2<<20)+1),
		"trailing":  `{"sandboxes":[]} {}`,
	} {
		t.Run(name, func(t *testing.T) {
			client := &http.Client{Transport: clientFunc(func(*http.Request) (*http.Response, error) { return response(http.StatusOK, body), nil })}
			err := executeWithClient([]string{"--api", "http://api", "sandbox", "list"}, &strings.Builder{}, client)
			require.Error(t, err)
		})
	}
}

func TestScenarioPublishRejectsSymlinkOutsideDirectory(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "topology.hcl")
	require.NoError(t, os.WriteFile(outside, []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\n"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, "topology.hcl")))
	err := executeWithClient([]string{"--api", "http://api", "scenario", "publish", dir}, &strings.Builder{}, &http.Client{Transport: clientFunc(func(*http.Request) (*http.Response, error) { t.Fatal("HTTP must not be called"); return nil, nil })})
	require.ErrorContains(t, err, "stay within")
}

type clientFunc func(*http.Request) (*http.Response, error)

func (f clientFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
