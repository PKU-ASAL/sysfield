package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/ansible"
	"github.com/pku-asal/cyberfield/internal/adapters/artifact"
	"github.com/pku-asal/cyberfield/internal/adapters/postgres"
	"github.com/pku-asal/cyberfield/internal/adapters/secret"
	"github.com/pku-asal/cyberfield/internal/adapters/sysbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/stretchr/testify/require"
)

func TestPrivilegedSandboxInitialization(t *testing.T) {
	if os.Getenv("CYBERFIELD_INITIALIZATION_E2E") != "1" {
		t.Skip("CYBERFIELD_INITIALIZATION_E2E=1 is required; skipping privileged initialization E2E")
	}
	dsn := requireE2EEnv(t, "CYBERFIELD_TEST_DATABASE_URL", "PostgreSQL test database is required")
	sysboxURL := requireE2EEnv(t, "CYBERFIELD_INITIALIZATION_E2E_SYSBOX_URL", "live Sysbox API URL is required")
	token := requireE2EEnv(t, "CYBERFIELD_INITIALIZATION_E2E_SYSBOX_TOKEN", "Sysbox bearer token is required")
	agentID := requireE2EEnv(t, "CYBERFIELD_INITIALIZATION_E2E_AGENT_ID", "owning Sysbox Agent ID is required")
	topology := requireE2EEnv(t, "CYBERFIELD_INITIALIZATION_E2E_TOPOLOGY", "existing Docker-backed topology is required")
	node := requireE2EEnv(t, "CYBERFIELD_INITIALIZATION_E2E_NODE", "logical node in the topology is required")
	require.Regexp(t, regexp.MustCompile(`^[A-Za-z0-9_-]+$`), node, "CYBERFIELD_INITIALIZATION_E2E_NODE must contain only letters, digits, underscore, or hyphen")
	ansibleBinary := os.Getenv("CYBERFIELD_ANSIBLE_PLAYBOOK")
	if ansibleBinary == "" {
		ansibleBinary = "ansible-playbook"
	}
	if _, err := exec.LookPath(ansibleBinary); err != nil {
		t.Skip("ansible-playbook is unavailable; skipping privileged initialization E2E")
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("Docker CLI is unavailable; skipping privileged initialization E2E")
	}
	if err := exec.Command(docker, "info").Run(); err != nil {
		t.Skip("Docker daemon is unavailable; skipping privileged initialization E2E")
	}

	httpClient := &http.Client{Timeout: 10 * time.Second}
	requireDockerTopology(t, httpClient, sysboxURL, token, topology)
	requireHealthyOwningAgent(t, httpClient, sysboxURL, token, topology, agentID)

	ctx := context.Background()
	dsn = testdb.IsolatedDSN(t, dsn)
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	trustedParent := "."
	if configured := os.Getenv("CYBERFIELD_INITIALIZATION_E2E_TRUSTED_ROOT"); configured != "" {
		require.True(t, filepath.IsAbs(configured), "CYBERFIELD_INITIALIZATION_E2E_TRUSTED_ROOT must be absolute")
		trustedParent = configured
	}
	trustedRoot, err := os.MkdirTemp(trustedParent, ".cyberfield-init-e2e-")
	require.NoError(t, err)
	trustedRoot, err = filepath.Abs(trustedRoot)
	require.NoError(t, err)
	require.NoError(t, os.Chmod(trustedRoot, 0o700))
	t.Cleanup(func() { _ = os.RemoveAll(trustedRoot) })

	bundleRoot := filepath.Join(trustedRoot, "scenario")
	require.NoError(t, os.MkdirAll(filepath.Join(bundleRoot, "initialize"), 0o700))
	destinationSuffix := make([]byte, 12)
	_, err = rand.Read(destinationSuffix)
	require.NoError(t, err)
	destination := "/tmp/cyberfield-initialization-e2e-proof-" + hex.EncodeToString(destinationSuffix)
	require.NoError(t, os.WriteFile(filepath.Join(bundleRoot, "scenario.yaml"), []byte("name: privileged-e2e\nprovider: sysbox\nsource: topology.hcl\ninitialization: initialize/manifest.yaml\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(bundleRoot, "topology.hcl"), []byte(fmt.Sprintf("resource \"sysbox_node\" %q {}\n", node)), 0o600))
	manifest := fmt.Sprintf("version: 1\nadapter: ansible\nplaybook: initialize/playbook.yaml\ntimeout_seconds: 120\nvalues:\n  - key: proof\n    purpose: canary\n    generator: {type: random_token, bytes: 24}\n    expose_as: PROOF\nverifications:\n  - key: proof\n    type: command_digest\n    node: %s\n    argv: [sh, -c, \"sha256sum %s | cut -d' ' -f1\"]\n", node, destination)
	require.NoError(t, os.WriteFile(filepath.Join(bundleRoot, "initialize", "manifest.yaml"), []byte(manifest), 0o600))
	playbook := fmt.Sprintf("- hosts: %s\n  gather_facts: false\n  tasks:\n    - ansible.builtin.copy:\n        content: \"{{ cyberfield_values.proof }}\"\n        dest: %s\n        mode: \"0400\"\n      no_log: true\n", node, destination)
	require.NoError(t, os.WriteFile(filepath.Join(bundleRoot, "initialize", "playbook.yaml"), []byte(playbook), 0o600))
	raw, descriptor, err := scenario.BuildBundle(bundleRoot)
	require.NoError(t, err)
	artifacts := artifact.NewLocalStore(filepath.Join(trustedRoot, "artifacts"))
	stored, err := artifacts.Put(ctx, bytes.NewReader(raw))
	require.NoError(t, err)
	require.Equal(t, descriptor.Digest, stored.Digest)
	revision, err := scenario.NewScenarioRevisionWithBundle("privileged-e2e", "sysbox", "topology.hcl", []byte(fmt.Sprintf("resource \"sysbox_node\" %q {}\n", node)), descriptor)
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("privileged-e2e-box", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	handle, err := sandbox.NewProviderHandle(json.RawMessage(fmt.Sprintf(`{"topology":%q,"agent_id":%q}`, topology, agentID)))
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: "privileged-e2e-existing", InstanceKey: topology, Status: sandbox.OperationSucceeded, Handle: handle}))
	require.NoError(t, box.MarkInitializing(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	masterKey := make([]byte, 32)
	_, err = rand.Read(masterKey)
	require.NoError(t, err)
	secrets, err := secret.NewLocalStore(filepath.Join(trustedRoot, "secrets"), masterKey)
	require.NoError(t, err)
	pluginSource, err := filepath.Abs(filepath.Join("..", "..", "packages", "ansible-connection", "src", "cyberfield_ansible", "plugins", "connection", "cyberfield_sysbox.py"))
	require.NoError(t, err)
	pluginPath := filepath.Join(trustedRoot, "plugins", "connection")
	require.NoError(t, os.MkdirAll(pluginPath, 0o700))
	pluginRaw, err := os.ReadFile(pluginSource)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(pluginPath, "cyberfield_sysbox.py"), pluginRaw, 0o600))
	ansibleExecutor, err := ansible.NewHostExecutor(ansible.Config{Binary: ansibleBinary, PluginPath: pluginPath, WorkRoot: filepath.Join(trustedRoot, "ansible"), SysboxToken: token, MaxTimeout: 3 * time.Minute})
	if err != nil {
		if strings.Contains(err.Error(), "ansible-playbook version") || strings.Contains(err.Error(), "unsupported ansible-core version") {
			t.Skipf("ansible-core 2.21.x runtime is unavailable: %v", err)
		}
		require.NoError(t, err, "configure trusted Ansible executor")
	}
	guest, err := sysbox.NewGuestExecutor(sysboxURL, httpClient, token, 250*time.Millisecond, 480)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cleanupCancel()
		result, cleanupErr := guest.Exec(cleanupCtx, topology, node, initialization.GuestExecutionRequest{Argv: []string{"rm", "-f", destination}, TimeoutSeconds: 30})
		if cleanupErr != nil || result.ExitCode != 0 {
			t.Errorf("remove privileged E2E proof: status=%s exit=%d err=%v", result.Status, result.ExitCode, cleanupErr)
		}
	})
	values := initialization.NewGeneratedValueService(store, secrets)
	initializer := initialization.NewInitializer(store, store, artifacts, values, ansibleExecutor, sysboxURL, 3)
	verifier := initialization.NewInitializationVerifier(store, store, artifacts, initialization.NewValueVerifier(guest), sysboxURL, 3)
	require.NoError(t, initializer.Handle(ctx, initialization.InitializationJob{SandboxID: box.ID(), Generation: 1}))
	require.NoError(t, verifier.Handle(ctx, initialization.VerificationJob{SandboxID: box.ID(), Generation: 1}))
	ready, err := store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxReady, ready.State())
}

func requireE2EEnv(t *testing.T, key, description string) string {
	t.Helper()
	value := os.Getenv(key)
	if value == "" {
		t.Skipf("%s (%s); skipping privileged initialization E2E", description, key)
	}
	return value
}

func fetchSysboxE2E(client *http.Client, baseURL, token, path string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(baseURL, "/")+path, nil)
	if err != nil {
		return nil, fmt.Errorf("build Sysbox prerequisite request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request Sysbox prerequisite %s: %w", path, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Sysbox prerequisite %s returned HTTP %d", path, response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("read Sysbox prerequisite %s: %w", path, err)
	}
	if len(raw) > 1<<20 {
		return nil, fmt.Errorf("Sysbox prerequisite %s response exceeds 1 MiB", path)
	}
	return raw, nil
}

func requireDockerTopology(t *testing.T, client *http.Client, baseURL, token, topology string) {
	t.Helper()
	raw, err := fetchSysboxE2E(client, baseURL, token, "/v1/topologies/"+url.PathEscape(topology)+"/hcl")
	require.NoError(t, err)
	if !strings.Contains(string(raw), `substrate "docker"`) {
		t.Skip("configured Sysbox topology is not Docker-backed; skipping privileged initialization E2E")
	}
}

func requireHealthyOwningAgent(t *testing.T, client *http.Client, baseURL, token, topology, agentID string) {
	t.Helper()
	raw, err := fetchSysboxE2E(client, baseURL, token, "/v1/topologies/"+url.PathEscape(topology)+"/health")
	require.NoError(t, err)
	handleE2EValidation(t, validateTopologyHealth(raw))
	agent, err := fetchSysboxE2E(client, baseURL, token, "/v1/agents/"+url.PathEscape(agentID))
	require.NoError(t, err)
	inventory, err := fetchSysboxE2E(client, baseURL, token, "/v1/agents/"+url.PathEscape(agentID)+"/inventory")
	require.NoError(t, err)
	handleE2EValidation(t, validateHealthyOwningAgent(agent, inventory, agentID, topology))
}

type e2ePrerequisiteError struct{ reason string }

func (e *e2ePrerequisiteError) Error() string { return e.reason }

func handleE2EValidation(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		return
	}
	var prerequisite *e2ePrerequisiteError
	if errors.As(err, &prerequisite) {
		t.Skipf("%v; skipping privileged initialization E2E", prerequisite)
	}
	require.NoError(t, err)
}

func validateTopologyHealth(raw []byte) error {
	var health struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(raw, &health); err != nil || health.Status == "" {
		return fmt.Errorf("configured Sysbox topology health response is invalid")
	}
	if health.Status != "healthy" {
		return &e2ePrerequisiteError{reason: "configured Sysbox topology is not healthy"}
	}
	return nil
}

func validateHealthyOwningAgent(agentRaw, inventoryRaw []byte, agentID, topology string) error {
	var agent struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.Unmarshal(agentRaw, &agent); err != nil {
		return fmt.Errorf("configured Sysbox Agent response is invalid")
	}
	if agent.ID != agentID || agent.Status == "" {
		return fmt.Errorf("configured Sysbox Agent response is invalid")
	}
	if agent.Status != "online" {
		return &e2ePrerequisiteError{reason: "configured Sysbox Agent is not online"}
	}
	var inventory struct {
		AgentID    string `json:"agent_id"`
		Stale      bool   `json:"stale"`
		Topologies []struct {
			Topology  string `json:"topology"`
			Available bool   `json:"available"`
		} `json:"topologies"`
	}
	if err := json.Unmarshal(inventoryRaw, &inventory); err != nil || inventory.AgentID != agentID {
		return fmt.Errorf("configured Sysbox Agent inventory is invalid")
	}
	if inventory.Stale {
		return &e2ePrerequisiteError{reason: "configured Sysbox Agent inventory is stale"}
	}
	for _, item := range inventory.Topologies {
		if item.Topology == topology && item.Available {
			return nil
		}
	}
	return &e2ePrerequisiteError{reason: fmt.Sprintf("configured Sysbox Agent does not own topology %q", topology)}
}

func TestValidateHealthyOwningAgent(t *testing.T) {
	tests := []struct {
		name      string
		agent     string
		inventory string
		wantError string
	}{
		{name: "online owner", agent: `{"id":"host-a","status":"online"}`, inventory: `{"agent_id":"host-a","stale":false,"topologies":[{"topology":"lab","available":true}]}`},
		{name: "offline", agent: `{"id":"host-a","status":"offline"}`, inventory: `{"agent_id":"host-a","topologies":[{"topology":"lab","available":true}]}`, wantError: "not online"},
		{name: "stale inventory", agent: `{"id":"host-a","status":"online"}`, inventory: `{"agent_id":"host-a","stale":true,"topologies":[{"topology":"lab","available":true}]}`, wantError: "inventory is stale"},
		{name: "different owner", agent: `{"id":"host-a","status":"online"}`, inventory: `{"agent_id":"host-a","topologies":[{"topology":"other","available":true}]}`, wantError: "does not own topology"},
		{name: "unavailable topology", agent: `{"id":"host-a","status":"online"}`, inventory: `{"agent_id":"host-a","topologies":[{"topology":"lab","available":false}]}`, wantError: "does not own topology"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateHealthyOwningAgent([]byte(test.agent), []byte(test.inventory), "host-a", "lab")
			if test.wantError == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, test.wantError)
			}
		})
	}
}

func TestSysboxE2EGetRejectsTransportAndHTTPFailures(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			defer server.Close()
			_, err := fetchSysboxE2E(server.Client(), server.URL, "token", "/v1/test")
			require.ErrorContains(t, err, fmt.Sprintf("HTTP %d", status))
		})
	}
	_, err := fetchSysboxE2E(&http.Client{Transport: failingRoundTripper{}}, "http://sysbox.invalid", "token", "/v1/test")
	require.ErrorContains(t, err, "request Sysbox prerequisite")
}

func TestSysboxE2EValidationRejectsMalformedJSONAsFailure(t *testing.T) {
	require.ErrorContains(t, validateTopologyHealth([]byte("not-json")), "invalid")
	err := validateHealthyOwningAgent([]byte("not-json"), []byte(`{}`), "host-a", "lab")
	require.ErrorContains(t, err, "response is invalid")
	var prerequisite *e2ePrerequisiteError
	require.NotErrorAs(t, err, &prerequisite)
}

type failingRoundTripper struct{}

func (failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("transport unavailable")
}
