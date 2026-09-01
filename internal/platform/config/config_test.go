package config

import (
	"bytes"
	"encoding/base64"
	"net/netip"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	t.Setenv("CYBERFIELD_SYSBOX_TOKEN", "test-token")
	cfg, err := Load("")
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:9880", cfg.ListenAddress)
	require.Equal(t, "all", cfg.Mode)
	require.Equal(t, 30*time.Second, cfg.HTTPTimeout)
	require.Equal(t, 4, cfg.WorkerConcurrency)
	require.Equal(t, 2, cfg.CompetitionParallelism)
	require.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), cfg.NetworkAddressSpace)
	require.Equal(t, 24, cfg.NetworkSubnetBits)
	require.Equal(t, 10*time.Minute, cfg.NetworkLeaseCooldown)
	require.Equal(t, netip.MustParsePrefix("10.250.0.0/24"), cfg.IngressRunnerClientPool)
	require.Contains(t, cfg.NetworkReservedCIDRs, cfg.IngressRunnerClientPool)
	require.False(t, cfg.TetragonEnabled)
	require.Empty(t, cfg.TetragonHealthURL)
	require.Equal(t, "tetragon://sandbox/{{ sandbox_id }}?generation={{ generation }}&assignment={{ assignment_id }}", cfg.TetragonExternalRefTemplate)
}

func TestLoadTetragonObservationConfiguration(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_MODE", "api")
	t.Setenv("CYBERFIELD_OBSERVATION_ENABLED", "true")
	t.Setenv("CYBERFIELD_OBSERVATION_HEALTH_URL", "http://tetragon:2112/healthz")
	t.Setenv("CYBERFIELD_OBSERVATION_EXTERNAL_REF_TEMPLATE", "https://logs.example/tetragon?sandbox={{ sandbox_id }}")

	cfg, err := Load("api")
	require.NoError(t, err)
	require.True(t, cfg.TetragonEnabled)
	require.Equal(t, "http://tetragon:2112/healthz", cfg.TetragonHealthURL)
	require.Equal(t, "https://logs.example/tetragon?sandbox={{ sandbox_id }}", cfg.TetragonExternalRefTemplate)
}

func TestLoadAddsRunnerClientPoolToReservedNetworksOnce(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_MODE", "api")
	t.Setenv("CYBERFIELD_INGRESS_RUNNER_CLIENT_POOL", "10.23.250.0/24")
	t.Setenv("CYBERFIELD_NETWORK_ADDRESS_SPACE", "10.23.0.0/16")
	t.Setenv("CYBERFIELD_NETWORK_RESERVED_CIDRS", "10.23.250.0/24,192.0.2.0/24")

	cfg, err := Load("api")
	require.NoError(t, err)
	require.Equal(t, netip.MustParsePrefix("10.23.250.0/24"), cfg.IngressRunnerClientPool)
	require.Equal(t, []netip.Prefix{
		netip.MustParsePrefix("10.23.250.0/24"),
		netip.MustParsePrefix("192.0.2.0/24"),
	}, cfg.NetworkReservedCIDRs)
}

func TestLoadRejectsInvalidRunnerClientPool(t *testing.T) {
	for name, value := range map[string]string{
		"malformed":  "not-a-prefix",
		"IPv6":       "fd00::/64",
		"unmasked":   "10.250.0.1/24",
		"no clients": "10.250.0.0/31",
		"too broad":  "10.0.0.0/15",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
			t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
			t.Setenv("CYBERFIELD_MODE", "api")
			t.Setenv("CYBERFIELD_INGRESS_RUNNER_CLIENT_POOL", value)
			_, err := Load("api")
			require.ErrorContains(t, err, "CYBERFIELD_INGRESS_RUNNER_CLIENT_POOL")
		})
	}
}

func TestLoadNetworkConfiguration(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_MODE", "api")
	t.Setenv("CYBERFIELD_NETWORK_ADDRESS_SPACE", "10.23.0.0/16")
	t.Setenv("CYBERFIELD_NETWORK_SUBNET_BITS", "24")
	t.Setenv("CYBERFIELD_NETWORK_LEASE_COOLDOWN", "20m")
	cfg, err := Load("api")
	require.NoError(t, err)
	require.Equal(t, netip.MustParsePrefix("10.23.0.0/16"), cfg.NetworkAddressSpace)
	require.Equal(t, 24, cfg.NetworkSubnetBits)
	require.Equal(t, 20*time.Minute, cfg.NetworkLeaseCooldown)
}

func TestLoadRejectsInvalidNetworkConfiguration(t *testing.T) {
	for name, test := range map[string]struct{ key, value string }{
		"invalid address space": {"CYBERFIELD_NETWORK_ADDRESS_SPACE", "not-a-prefix"},
		"ipv6 address space":    {"CYBERFIELD_NETWORK_ADDRESS_SPACE", "fd00::/64"},
		"host address":          {"CYBERFIELD_NETWORK_ADDRESS_SPACE", "10.0.0.1/8"},
		"wrong subnet bits":     {"CYBERFIELD_NETWORK_SUBNET_BITS", "25"},
		"non-specific subnet":   {"CYBERFIELD_NETWORK_ADDRESS_SPACE", "10.0.0.0/24"},
		"zero cooldown":         {"CYBERFIELD_NETWORK_LEASE_COOLDOWN", "0s"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
			t.Setenv("CYBERFIELD_MODE", "api")
			t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
			t.Setenv(test.key, test.value)
			_, err := Load("api")
			require.Error(t, err)
		})
	}
}

func TestAPIModeDoesNotRequireSysbox(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "")
	t.Setenv("CYBERFIELD_MODE", "api")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	_, err := Load("api")
	require.NoError(t, err)
}

func TestAPIModeRequiresAdminToken(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "")

	_, err := Load("api")
	require.ErrorContains(t, err, "CYBERFIELD_ADMIN_TOKEN")
}

func TestIngressProductConfigurationRequiresAdminAndEncryptedProfiles(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_INGRESS_ENDPOINT", "gateway.example:51820")
	t.Setenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY", validGatewayPublicKey())
	t.Setenv("CYBERFIELD_INGRESS_HELPER_SOCKET", "/run/cyberfield/ingress.sock")
	_, err := Load("api")
	require.ErrorContains(t, err, "CYBERFIELD_ADMIN_TOKEN")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	_, err = Load("api")
	require.ErrorContains(t, err, "CYBERFIELD_SECRET_DIRECTORY")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))
	_, err = Load("api")
	require.NoError(t, err)
}

func TestAPIIngressProductDoesNotRequireAgentSocket(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_INGRESS_ENDPOINT", "gateway.example:51820")
	t.Setenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY", validGatewayPublicKey())
	t.Setenv("CYBERFIELD_INGRESS_HELPER_SOCKET", "")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32)))

	cfg, err := Load("api")
	require.NoError(t, err)
	require.Empty(t, cfg.IngressHelperSocket)
}

func TestWorkerIngressRequiresAgentSocket(t *testing.T) {
	setWorkerEnvironment(t)
	t.Setenv("CYBERFIELD_INGRESS_ENDPOINT", "gateway.example:51820")
	t.Setenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY", validGatewayPublicKey())
	t.Setenv("CYBERFIELD_INGRESS_HELPER_SOCKET", "")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")

	_, err := Load("worker")
	require.ErrorContains(t, err, "CYBERFIELD_INGRESS_HELPER_SOCKET")
}

func TestLoadRejectsInvalidIngressEndpoint(t *testing.T) {
	for name, endpoint := range map[string]string{
		"missing port": "gateway.example",
		"missing host": ":51820",
		"zero port":    "gateway.example:0",
		"large port":   "gateway.example:65536",
		"url":          "https://gateway.example:51820",
	} {
		t.Run(name, func(t *testing.T) {
			setIngressAPIEnvironment(t)
			t.Setenv("CYBERFIELD_INGRESS_ENDPOINT", endpoint)
			_, err := Load("api")
			require.ErrorContains(t, err, "CYBERFIELD_INGRESS_ENDPOINT")
		})
	}
}

func TestLoadRejectsInvalidIngressGatewayPublicKey(t *testing.T) {
	for name, publicKey := range map[string]string{
		"malformed": "not-base64",
		"31 bytes":  base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 31)),
		"33 bytes":  base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 33)),
		"unpadded":  base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32)),
	} {
		t.Run(name, func(t *testing.T) {
			setIngressAPIEnvironment(t)
			t.Setenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY", publicKey)
			_, err := Load("api")
			require.ErrorContains(t, err, "CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY")
		})
	}
}

func TestLoadValidatesRequiredAndUnsafeValues(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	_, err := Load("")
	require.ErrorContains(t, err, "CYBERFIELD_DATABASE_URL")

	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "file:///tmp/sysbox")
	_, err = Load("")
	require.ErrorContains(t, err, "HTTP")

	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_WORKER_CONCURRENCY", "0")
	_, err = Load("")
	require.ErrorContains(t, err, "positive")

	t.Setenv("CYBERFIELD_WORKER_CONCURRENCY", "4")
	t.Setenv("CYBERFIELD_COMPETITION_PARALLELISM", "0")
	_, err = Load("")
	require.ErrorContains(t, err, "positive")
}

func TestModeOverridePrecedesModeSpecificValidation(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "")
	t.Setenv("CYBERFIELD_MODE", "all")
	cfg, err := Load("api")
	require.NoError(t, err)
	require.Equal(t, "api", cfg.Mode)
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	_, err = Load("worker")
	require.ErrorContains(t, err, "CYBERFIELD_SYSBOX_URL")
}

func TestWorkerRequiresSecretConfigurationButAPIDoesNot(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", "")
	t.Setenv("CYBERFIELD_MASTER_KEY", "")
	_, err := Load("api")
	require.NoError(t, err)
	_, err = Load("worker")
	require.ErrorContains(t, err, "SECRET_DIRECTORY")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", "bad")
	_, err = Load("worker")
	require.ErrorContains(t, err, "MASTER_KEY")
}

func TestWorkerLoadsBoundedAnsibleRuntimeConfiguration(t *testing.T) {
	setWorkerEnvironment(t)
	plugin := t.TempDir()
	work := t.TempDir()
	t.Setenv("CYBERFIELD_ANSIBLE_PLAYBOOK", "/opt/cyberfield/bin/ansible-playbook")
	t.Setenv("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", plugin)
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", work)
	t.Setenv("CYBERFIELD_ANSIBLE_TIMEOUT", "2m")
	t.Setenv("CYBERFIELD_ANSIBLE_MAX_OUTPUT_BYTES", "65536")
	cfg, err := Load("worker")
	require.NoError(t, err)
	require.Equal(t, "/opt/cyberfield/bin/ansible-playbook", cfg.AnsiblePlaybook)
	require.Equal(t, plugin, cfg.AnsiblePluginDirectory)
	require.Equal(t, work, cfg.AnsibleTempDirectory)
	require.Equal(t, 2*time.Minute, cfg.AnsibleTimeout)
	require.EqualValues(t, 65536, cfg.AnsibleMaxOutputBytes)
}

func TestWorkerRejectsUnsafeOrUnboundedAnsibleConfiguration(t *testing.T) {
	setWorkerEnvironment(t)
	absPlugin := t.TempDir()
	absTemp := t.TempDir()
	t.Setenv("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", "relative/plugin")
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", absTemp)
	_, err := Load("worker")
	require.ErrorContains(t, err, "PLUGIN_DIRECTORY")
	t.Setenv("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", absPlugin)
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", "relative/temp")
	_, err = Load("worker")
	require.ErrorContains(t, err, "TEMP_DIRECTORY")
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", absTemp)
	for name, value := range map[string]string{
		"CYBERFIELD_ANSIBLE_TIMEOUT":          "0s",
		"CYBERFIELD_ANSIBLE_MAX_OUTPUT_BYTES": "999999999",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("CYBERFIELD_ANSIBLE_TIMEOUT", "1m")
			t.Setenv("CYBERFIELD_ANSIBLE_MAX_OUTPUT_BYTES", "65536")
			t.Setenv(name, value)
			_, loadErr := Load("worker")
			require.Error(t, loadErr)
		})
	}
	require.True(t, filepath.IsAbs(absPlugin))
}

func TestAPIModeDoesNotRequireAnsibleRuntimeConfiguration(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", "")
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", "")
	_, err := Load("api")
	require.NoError(t, err)
}

func TestWorkerRequiresSysboxTokenButAPIDoesNot(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://db")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_ARTIFACT_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox.test")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("CYBERFIELD_SYSBOX_TOKEN", "")

	_, err := Load("worker")
	require.ErrorContains(t, err, "CYBERFIELD_SYSBOX_TOKEN")

	cfg, err := Load("api")
	require.NoError(t, err)
	require.Empty(t, cfg.SysboxToken)
}

func setWorkerEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_SYSBOX_TOKEN", "test-token")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	t.Setenv("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", t.TempDir())
}

func setIngressAPIEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_ADMIN_TOKEN", "admin-secret")
	t.Setenv("CYBERFIELD_SECRET_DIRECTORY", t.TempDir())
	t.Setenv("CYBERFIELD_MASTER_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))
	t.Setenv("CYBERFIELD_INGRESS_ENDPOINT", "gateway.example:51820")
	t.Setenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY", validGatewayPublicKey())
}

func validGatewayPublicKey() string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
}
