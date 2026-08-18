package compose

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSysboxHealthcheckRequiresConfiguredCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		case "/v1/agents/pilot-agent":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "pilot-agent", "status": "online", "capabilities": []string{"docker", "network", "veth"}})
		case "/v1/agents/pilot-agent/inventory":
			_ = json.NewEncoder(w).Encode(map[string]any{"agent_id": "pilot-agent", "status": "fresh", "stale": false, "capabilities": []string{"docker", "network", "veth"}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	cmd := exec.Command("sh", "healthcheck-sysbox.sh")
	cmd.Env = append(cmd.Environ(),
		"CYBERFIELD_SYSBOX_URL="+server.URL,
		"CYBERFIELD_SYSBOX_TOKEN=test-token",
		"CYBERFIELD_SYSBOX_AGENT_ID=pilot-agent",
		"CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES=docker,firecracker,libvirt,network,tap,veth,guest-exec,guest-file",
	)
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "missing required capabilities")
}

func TestSysboxHealthcheckAcceptsCompleteConfiguredCapabilities(t *testing.T) {
	required := []string{"docker", "firecracker", "libvirt", "network", "tap", "veth", "guest-exec", "guest-file"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/health":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
		case "/v1/agents/pilot-agent":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "pilot-agent", "status": "online", "capabilities": required})
		case "/v1/agents/pilot-agent/inventory":
			_ = json.NewEncoder(w).Encode(map[string]any{"agent_id": "pilot-agent", "status": "fresh", "stale": false, "capabilities": required})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	cmd := exec.Command("sh", "healthcheck-sysbox.sh")
	cmd.Env = append(cmd.Environ(),
		"CYBERFIELD_SYSBOX_URL="+server.URL,
		"CYBERFIELD_SYSBOX_TOKEN=test-token",
		"CYBERFIELD_SYSBOX_AGENT_ID=pilot-agent",
		"CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES="+strings.Join(required, ","),
	)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
}
