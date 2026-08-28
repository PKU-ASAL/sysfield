package contract_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/scenarioverify"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestTrialScenarioBundles(t *testing.T) {
	tests := []struct {
		name                         string
		nodes                        int
		docker, firecracker, libvirt int
		canaryNode                   string
		firewallTarget               string
		serviceChecks, networkChecks int
	}{
		{"test-small", 3, 3, 0, 0, "application", "database", 3, 3},
		{"test-mixed", 10, 6, 3, 1, "api", "api", 10, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join("..", "..", "assets", "scenarios", tt.name)
			manifest, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
			require.NoError(t, err)
			var metadata struct{ Name, Provider, Source, Initialization, Verification string }
			require.NoError(t, yaml.Unmarshal(manifest, &metadata))
			require.Equal(t, tt.name, metadata.Name)
			require.Equal(t, "sysbox", metadata.Provider)
			hcl, err := os.ReadFile(filepath.Join(root, metadata.Source))
			require.NoError(t, err)
			require.Equal(t, tt.nodes, countResource(hcl, `resource "sysbox_node"`), "node count")
			require.Equal(t, tt.nodes, strings.Count(string(hcl), "\n  vcpus = 1\n"), "every node must declare a preflight CPU envelope")
			require.Equal(t, tt.nodes, strings.Count(string(hcl), "\n  memory = \""), "every node must declare a preflight memory envelope")
			require.Equal(t, tt.docker, countNodeSubstrate(hcl, "docker"))
			require.Equal(t, tt.firecracker, countNodeSubstrate(hcl, "firecracker"))
			require.Equal(t, tt.libvirt, countNodeSubstrate(hcl, "libvirt"))
			require.Contains(t, string(hcl), `source = "python:3.13-bookworm"`)
			require.Equal(t, 1, countResource(hcl, `resource "sysbox_firewall"`))
			require.Contains(t, string(hcl), `attach_to       = sysbox_node.`+tt.firewallTarget+`.id`)
			require.Contains(t, string(hcl), `default_input   = "drop"`)
			require.Contains(t, string(hcl), "${CYBERFIELD_INSTANCE_HOST_")
			initRaw, err := os.ReadFile(filepath.Join(root, metadata.Initialization))
			require.NoError(t, err)
			require.Contains(t, string(initRaw), "purpose: canary")
			require.Contains(t, string(initRaw), "node: "+tt.canaryNode)
			playbook, err := os.ReadFile(filepath.Join(root, "initialization", "playbook.yaml"))
			require.NoError(t, err)
			require.Contains(t, string(playbook), "ansible.builtin.file:")
			require.Contains(t, string(playbook), "path: /tmp/cyberfield/www")
			require.Contains(t, string(playbook), "python3 -m http.server", "nodes must run real inspectable services")
			require.Contains(t, string(playbook), "test -x /usr/bin/curl", "runtime artifacts must provide the verifier binary")
			require.NotContains(t, string(playbook), "apk add")
			require.NotContains(t, string(playbook), "apt-get")
			if tt.name == "test-mixed" {
				require.NotContains(t, string(hcl), `env("SYSBOX_KERNEL")`)
				require.NotContains(t, string(hcl), `env("SYSBOX_ROOTFS")`)
				require.NotContains(t, string(hcl), `env("SYSBOX_QCOW2")`)
			}
			require.NotEmpty(t, metadata.Verification)
			verificationRaw, err := os.ReadFile(filepath.Join(root, metadata.Verification))
			require.NoError(t, err)
			verification, err := scenarioverify.ParseManifest(verificationRaw)
			require.NoError(t, err)
			require.Len(t, verification.ServiceChecks, tt.serviceChecks)
			require.Len(t, verification.NetworkChecks, tt.networkChecks)
			for _, check := range verification.ServiceChecks {
				require.Equal(t, "/usr/bin/curl", check.Argv[0])
			}
			for _, check := range verification.NetworkChecks {
				if check.Expectation == scenarioverify.ExpectationDeny {
					require.Equal(t, scenarioverify.DenyReasonTimeout, check.DenyReason)
				}
			}
			nodes, err := scenario.ParseTopologyLogicalNodes(hcl)
			require.NoError(t, err)
			require.NoError(t, verification.ValidateNodes(nodes))
			require.NoError(t, initialization.BundleValidator{}.ValidateInitializationBundle(initRaw, playbook, nodes))
			_, _, err = scenario.BuildBundle(root)
			require.NoError(t, err)
			if tt.name == "test-small" {
				requireNetworkCheck(t, verification, "gateway-to-application", "gateway", "application", scenarioverify.ExpectationAllow)
				requireNetworkCheck(t, verification, "gateway-to-database-denied", "gateway", "database", scenarioverify.ExpectationDeny)
			}
			if tt.name == "test-mixed" {
				requireNetworkCheck(t, verification, "public-to-worker", "public", "worker", scenarioverify.ExpectationAllow)
				requireNetworkCheck(t, verification, "api-to-legacy", "api", "legacy", scenarioverify.ExpectationAllow)
				requireNetworkCheck(t, verification, "database-to-legacy", "database", "legacy", scenarioverify.ExpectationAllow)
			}
		})
	}
}

func requireNetworkCheck(t *testing.T, manifest scenarioverify.Manifest, name, source, target, expectation string) {
	t.Helper()
	for _, check := range manifest.NetworkChecks {
		if check.Name == name {
			require.Equal(t, source, check.SourceNode)
			require.Equal(t, target, check.TargetNode)
			require.Equal(t, expectation, check.Expectation)
			return
		}
	}
	t.Fatalf("network check %q is missing", name)
}

func countResource(raw []byte, token string) int { return strings.Count(string(raw), token) }
func countNodeSubstrate(raw []byte, substrate string) int {
	re := regexp.MustCompile(`substrate\s*=\s*substrate\.` + substrate + `\.`)
	count := len(re.FindAll(raw, -1))
	// The bundle has one image per runtime and the mixed bundle has one
	// additional Firecracker kernel; those declarations are not nodes.
	if count > 0 {
		switch substrate {
		case "firecracker":
			count -= 2
		default:
			count--
		}
	}
	return count
}
