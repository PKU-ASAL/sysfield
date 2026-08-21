package contract_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

const (
	ingressContainerUser = "10002:10001"
	workerContainerUser  = "10001:10001"
)

func TestIngressContainerRunsAsDedicatedNonRootUserWithOnlyNetAdmin(t *testing.T) {
	root := filepath.Join("..", "..")
	dockerfile := readDeploymentFile(t, filepath.Join(root, "deployments", "docker", "Dockerfile.ingress"))
	require.Contains(t, dockerfile, "groupadd --system --gid 10001 cyberfield")
	require.Contains(t, dockerfile, "useradd --no-create-home --uid 10002 --gid cyberfield --shell /usr/sbin/nologin cyberfield-ingress")
	require.Contains(t, dockerfile, "setcap cap_net_admin=ep /usr/local/bin/cyberfield-ingress")
	require.Contains(t, dockerfile, "USER 10002:10001")

	var compose struct {
		Services map[string]struct {
			User        string   `yaml:"user"`
			CapAdd      []string `yaml:"cap_add"`
			CapDrop     []string `yaml:"cap_drop"`
			SecurityOpt []string `yaml:"security_opt"`
			Volumes     []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))), &compose))
	agent := compose.Services["ingress-agent"]
	require.Equal(t, ingressContainerUser, agent.User)
	require.Equal(t, []string{"NET_ADMIN"}, agent.CapAdd)
	require.Equal(t, []string{"ALL"}, agent.CapDrop)
	require.NotContains(t, agent.SecurityOpt, "no-new-privileges:true")
	require.Contains(t, agent.Volumes, "${CYBERFIELD_INGRESS_PRIVATE_KEY_FILE:-../../data/runtime/ingress-gateway-private.key}:/run/secrets/ingress.key:ro")

	worker := compose.Services["cyberfield-worker"]
	require.Equal(t, workerContainerUser, worker.User)
	require.Contains(t, worker.Volumes, "cyberfield-ingress-runtime:/run/cyberfield:ro")
}

func TestIngressDeploymentDocumentsPrivateHostPermissions(t *testing.T) {
	root := filepath.Join("..", "..")
	env := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", ".env.example"))
	require.Contains(t, env, "CYBERFIELD_INGRESS_RUNTIME_VOLUME=cyberfield-prod-ingress-runtime")
	compose := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))
	require.Contains(t, compose, "XTABLES_LOCKFILE: /run/cyberfield/xtables.lock")
	require.Contains(t, compose, `cyberfield-ingress-runtime:/run/cyberfield`)
	require.Contains(t, compose, `-ownership-state-file`)
	require.NotContains(t, compose, "systempaths=unconfined")
	var deployment struct {
		Services map[string]struct {
			Command []string `yaml:"command"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(compose), &deployment))
	require.NotContains(t, strings.Join(deployment.Services["ingress-agent"].Command, " "), `$$`, "Ingress arguments must not interpolate shell variables or private key material")

	unit := readDeploymentFile(t, filepath.Join(root, "deployments", "systemd", "cyberfield-ingress.service"))
	require.Contains(t, unit, "User=cyberfield-ingress")
	require.Contains(t, unit, "Group=cyberfield")
	require.Contains(t, unit, "RuntimeDirectoryMode=0750")
	require.Contains(t, unit, "CapabilityBoundingSet=CAP_NET_ADMIN")
	require.Contains(t, unit, "NoNewPrivileges=true")
	require.Contains(t, unit, "Environment=XTABLES_LOCKFILE=/run/cyberfield/xtables.lock")
	require.NotContains(t, unit, "User=root")

	docs := readDeploymentFile(t, filepath.Join(root, "docs", "operations", "ingress.md"))
	require.Contains(t, docs, "UID `10002`")
	require.Contains(t, docs, "GID `10001`")
	require.Contains(t, docs, "`cap_net_admin=ep`")
	require.Contains(t, docs, "install -d -o 10002 -g 10001 -m 0750 /run/cyberfield")
	require.Contains(t, docs, "install -o 10002 -g 10001 -m 0600")
	require.Contains(t, docs, `test "$(sysctl -n net.ipv4.ip_forward)" = 1`)
	require.NotContains(t, docs, "chmod 666")
	require.NotContains(t, docs, "chmod 0666")
	require.NotContains(t, docs, "no-new-privileges")
}

func TestControlPlaneCredentialsAreSeparatedByProcessRole(t *testing.T) {
	root := filepath.Join("..", "..")
	var compose struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))), &compose))
	api := compose.Services["cyberfield-api"].Environment
	worker := compose.Services["cyberfield-worker"].Environment

	require.Contains(t, api, "CYBERFIELD_ADMIN_TOKEN")
	require.NotContains(t, worker, "CYBERFIELD_ADMIN_TOKEN")
	require.NotContains(t, api, "CYBERFIELD_SYSBOX_TOKEN")
	require.NotContains(t, api, "CYBERFIELD_SYSBOX_URL")
	require.NotContains(t, api, "CYBERFIELD_INGRESS_HELPER_SOCKET")
	require.Contains(t, worker, "CYBERFIELD_SYSBOX_TOKEN")
	require.Contains(t, worker, "CYBERFIELD_SYSBOX_URL")
	require.Contains(t, worker, "CYBERFIELD_INGRESS_HELPER_SOCKET")
}

func TestControlPlaneImageInitializesPrivateRuntimeDirectories(t *testing.T) {
	root := filepath.Join("..", "..")
	dockerfile := readDeploymentFile(t, filepath.Join(root, "deployments", "docker", "Dockerfile.control-plane"))
	require.Contains(t, dockerfile, "chmod 0700 /var/lib/cyberfield/artifacts /var/lib/cyberfield/secrets /var/lib/cyberfield/ansible-runs")
	require.Contains(t, dockerfile, "chmod 0770 /run/cyberfield")
}

func TestAPIIsLoopbackOnlyByDefaultAndDocumentsTLSProxyBoundary(t *testing.T) {
	root := filepath.Join("..", "..")
	var compose struct {
		Services map[string]struct {
			Ports []string `yaml:"ports"`
		} `yaml:"services"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))), &compose))
	require.Equal(t, []string{"${CYBERFIELD_API_HOST_ADDR:-127.0.0.1}:${CYBERFIELD_API_PORT:-9880}:9880"}, compose.Services["cyberfield-api"].Ports)

	docs := readDeploymentFile(t, filepath.Join(root, "docs", "operations", "ingress.md"))
	require.Contains(t, docs, "TLS-terminating reverse proxy")
	require.Contains(t, docs, "never expose port 9880 directly to the public Internet over HTTP")
}

func TestComposeControlPlaneHasActiveHealthDependencies(t *testing.T) {
	root := filepath.Join("..", "..")
	compose := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))
	require.Contains(t, compose, "condition: service_healthy")
	require.Contains(t, compose, "cyberfield-api:")
	require.Contains(t, compose, "cyberfield-worker:")
	require.Contains(t, compose, "healthcheck:")
	require.Contains(t, compose, "cyberfield-sysbox-healthcheck")
	require.Contains(t, compose, "CYBERFIELD_SYSBOX_URL")
}

func TestComposeOwnsRestartableHeterogeneousSysboxExecutionPlane(t *testing.T) {
	root := filepath.Join("..", "..")
	compose := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))
	require.Contains(t, compose, "restart: unless-stopped", "PostgreSQL and every long-running control-plane service must survive a host reboot")
	for _, service := range []string{"sysbox-db-init:", "sysbox-api:", "sysbox-register:", "sysbox-agent:"} {
		require.Contains(t, compose, service)
	}
	require.Contains(t, compose, `network_mode: host`)
	require.Contains(t, compose, `pid: host`, "the Agent must resolve host Docker PIDs when moving veth devices")
	require.Contains(t, compose, `- /dev/kvm:/dev/kvm`)
	require.Contains(t, compose, `- /dev/net/tun:/dev/net/tun`)
	require.Contains(t, compose, `${CYBERFIELD_SYSBOX_DOCKER_SOCKET:-/var/run/docker.sock}:/var/run/docker.sock`)
	require.Contains(t, compose, `${CYBERFIELD_SYSBOX_LIBVIRT_SOCKET:-/var/run/libvirt/libvirt-sock}:/var/run/libvirt/libvirt-sock`)
	require.Contains(t, compose, `cap_add: ["NET_ADMIN", "NET_RAW", "SYS_ADMIN", "SYS_PTRACE", "DAC_OVERRIDE"]`)
	require.Contains(t, compose, `security_opt: ["apparmor=unconfined"]`)
	require.Contains(t, compose, `/run/netns:/run/netns:rshared`, "named network namespaces must survive an Agent container restart")
	sysboxDockerfile := readDeploymentFile(t, filepath.Join(root, "..", "sysbox", "Dockerfile"))
	require.Contains(t, sysboxDockerfile, "qemu-utils", "libvirt image provisioning requires qemu-img")
	require.Contains(t, sysboxDockerfile, "genisoimage", "libvirt cloud-init requires a NoCloud ISO builder")
	require.Contains(t, compose, `SYSBOX_PROVIDER_FIRECRACKER_BIN`)
	require.Contains(t, compose, `SYSBOX_PROVIDER_FIRECRACKER_KERNEL`)
	require.Contains(t, compose, `SYSBOX_PROVIDER_LIBVIRT_WORKDIR`)
	require.Contains(t, compose, `${CYBERFIELD_SYSBOX_STATE_DIRECTORY:?set CYBERFIELD_SYSBOX_STATE_DIRECTORY}:${CYBERFIELD_SYSBOX_STATE_DIRECTORY:?set CYBERFIELD_SYSBOX_STATE_DIRECTORY}`)
	require.Contains(t, compose, `${CYBERFIELD_SYSBOX_LIBVIRT_WORK_DIRECTORY:?set CYBERFIELD_SYSBOX_LIBVIRT_WORK_DIRECTORY}:${CYBERFIELD_SYSBOX_LIBVIRT_WORK_DIRECTORY:?set CYBERFIELD_SYSBOX_LIBVIRT_WORK_DIRECTORY}`)
	require.Contains(t, compose, `condition: service_completed_successfully`)
	require.Contains(t, compose, `CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES: ${CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES:-docker,network,tap,veth,firecracker,kvm,libvirt,guest-exec,guest-files}`)

	env := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", ".env.example"))
	for _, key := range []string{"CYBERFIELD_SYSBOX_SOURCE_DIRECTORY", "CYBERFIELD_SYSBOX_STATE_DIRECTORY", "CYBERFIELD_SYSBOX_CACHE_DIRECTORY", "CYBERFIELD_SYSBOX_FIRECRACKER_BINARY_FILE", "CYBERFIELD_SYSBOX_FIRECRACKER_KERNEL_FILE", "CYBERFIELD_SYSBOX_LIBVIRT_SOCKET", "CYBERFIELD_SYSBOX_LIBVIRT_WORK_DIRECTORY"} {
		require.Contains(t, env, key+"=")
	}
}

func TestOneCommandComposeLifecycleEntrypointsExist(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range []string{"scripts/cyberfield-up.sh", "scripts/cyberfield-down.sh", "scripts/cyberfield-status.sh"} {
		path := filepath.Join(root, name)
		info, err := os.Stat(path)
		require.NoError(t, err, name)
		require.NotEqual(t, 0, info.Mode()&0o111, name)
	}
	env := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", ".env.example"))
	require.Contains(t, env, "CYBERFIELD_SYSBOX_URL")
	require.Contains(t, env, "CYBERFIELD_SYSBOX_HEALTH_URL")
}

func TestComposeLifecycleDoesNotExecuteEnvironmentFile(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range []string{"scripts/cyberfield-up.sh", "scripts/cyberfield-down.sh", "scripts/cyberfield-status.sh"} {
		script := readDeploymentFile(t, filepath.Join(root, name))
		require.NotContains(t, script, `. "$env_file"`, name)
		require.Contains(t, script, `export "$key=$value"`, name)
		require.Contains(t, script, `*[!A-Z0-9_]*`, name)
	}
	up := readDeploymentFile(t, filepath.Join(root, "scripts", "cyberfield-up.sh"))
	require.Contains(t, up, `sh "$repo_root/scripts/pilot/heterogeneous-prereq.sh"`, "one-command startup must not depend on checkout executable bits")
	require.Contains(t, up, `stop sysbox-agent`, "the Agent must stop before sysbox-register can refresh its identity")
	require.NotContains(t, up, "sudo ")
	down := readDeploymentFile(t, filepath.Join(root, "scripts", "cyberfield-down.sh"))
	require.NotContains(t, down, "--remove-orphans")
	require.NotContains(t, down, ` compose --project-name "$project"`)
	require.Contains(t, down, `io.cyberfield.deployment`)
	require.Contains(t, down, `docker stop $containers`)
	require.Contains(t, down, `docker rm $containers`)
	require.Contains(t, up, `verify_project_ownership`)
	require.Contains(t, down, `verify_project_ownership`)
	require.Contains(t, up, `flock -x 9`)
	require.Contains(t, down, `flock -x 9`)
	compose := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "compose.yaml"))
	require.Contains(t, compose, `io.cyberfield.deployment`)
}

func TestSysboxHealthcheckAcceptsSecretsOnlyFromEnvironment(t *testing.T) {
	root := filepath.Join("..", "..")
	script := readDeploymentFile(t, filepath.Join(root, "deployments", "compose", "healthcheck-sysbox.sh"))
	require.Contains(t, script, `url=${CYBERFIELD_SYSBOX_URL:-}`)
	require.Contains(t, script, `token=${CYBERFIELD_SYSBOX_TOKEN:-}`)
	require.Contains(t, script, `agent=${CYBERFIELD_SYSBOX_AGENT_ID:-}`)
	require.NotContains(t, script, `${1:-`)
	require.NotContains(t, script, `${2:-`)
	require.NotContains(t, script, `${3:-`)
}

func TestIngressImageHasOnlyEffectiveNetAdmin(t *testing.T) {
	image := os.Getenv("CYBERFIELD_TEST_INGRESS_IMAGE")
	if image == "" || runtime.GOOS != "linux" {
		t.Skip("set CYBERFIELD_TEST_INGRESS_IMAGE on a Linux Docker host to run the image capability contract")
	}
	getcap := exec.Command("docker", "run", "--rm", "--network", "none", "--entrypoint", "getcap", image, "/usr/local/bin/cyberfield-ingress")
	output, err := getcap.CombinedOutput()
	require.NoError(t, err, string(output))
	require.Equal(t, "/usr/local/bin/cyberfield-ingress cap_net_admin=ep", strings.TrimSpace(string(output)))

	key := filepath.Join(t.TempDir(), "ingress.key")
	require.NoError(t, os.WriteFile(key, []byte("capability-contract\n"), 0o600))
	commandProbe := filepath.Join(filepath.Dir(key), "network-command-probe")
	require.NoError(t, os.WriteFile(commandProbe, []byte("#!/bin/sh\nawk '/^CapEff:/ {print $2}' /proc/self/status >>/tmp/network-command-capabilities\nif [ \"$*\" = \"-n net.ipv4.ip_forward\" ]; then printf '1\\n'; fi\n"), 0o755))
	args := []string{"run", "-d", "--network", "none", "--user", ingressContainerUser, "--cap-drop", "ALL", "--cap-add", "NET_ADMIN"}
	for _, target := range []string{"/usr/sbin/ip", "/usr/bin/wg", "/usr/sbin/nft", "/usr/sbin/iptables", "/usr/sbin/sysctl"} {
		args = append(args, "--mount", "type=bind,source="+commandProbe+",target="+target+",readonly")
	}
	args = append(args,
		"--mount", "type=bind,source="+key+",target=/run/ingress.key,readonly",
		"--entrypoint", "/usr/local/bin/cyberfield-ingress", image,
		"-socket", "/tmp/ingress.sock", "-private-key-file", "/run/ingress.key", "-listen-port", "51820",
	)
	start := exec.Command("docker", args...)
	output, err = start.CombinedOutput()
	require.NoError(t, err, string(output))
	containerID := strings.TrimSpace(string(output))
	t.Cleanup(func() {
		_ = exec.Command("docker", "stop", "-t", "1", containerID).Run()
		_ = exec.Command("docker", "rm", containerID).Run()
	})

	var capabilities []byte
	for range 20 {
		inspect := exec.Command("docker", "exec", containerID, "sh", "-c", "grep -E '^(CapEff|CapPrm|CapAmb):' /proc/1/status")
		capabilities, err = inspect.CombinedOutput()
		if err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.NoError(t, err, string(capabilities))
	lines := strings.Split(strings.TrimSpace(string(capabilities)), "\n")
	require.Len(t, lines, 3)
	require.Contains(t, lines, "CapEff:\t0000000000001000")
	require.Contains(t, lines, "CapPrm:\t0000000000001000")
	require.Contains(t, lines, "CapAmb:\t0000000000000000")

	var childCapabilities []byte
	for range 20 {
		inspect := exec.Command("docker", "exec", containerID, "cat", "/tmp/network-command-capabilities")
		childCapabilities, err = inspect.CombinedOutput()
		if err == nil && strings.TrimSpace(string(childCapabilities)) != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.NoError(t, err, string(childCapabilities))
	childLines := strings.Fields(string(childCapabilities))
	require.NotEmpty(t, childLines)
	for _, capability := range childLines {
		require.Equal(t, "0000000000001000", capability)
	}
}

func readDeploymentFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}
