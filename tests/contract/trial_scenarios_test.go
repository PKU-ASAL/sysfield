package contract_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestTrialScenarioBundles(t *testing.T) {
	tests := []struct {
		name                         string
		nodes                        int
		docker, firecracker, libvirt int
		canaryNode                   string
	}{
		{"trial-small", 3, 3, 0, 0, "application"},
		{"trial-mixed", 10, 6, 3, 1, "api"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := filepath.Join("..", "..", "scenarios", tt.name)
			manifest, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
			require.NoError(t, err)
			var metadata struct{ Name, Provider, Source, Initialization string }
			require.NoError(t, yaml.Unmarshal(manifest, &metadata))
			require.Equal(t, tt.name, metadata.Name)
			require.Equal(t, "sysbox", metadata.Provider)
			hcl, err := os.ReadFile(filepath.Join(root, metadata.Source))
			require.NoError(t, err)
			require.Equal(t, tt.nodes, countResource(hcl, `resource "sysbox_node"`), "node count")
			require.Equal(t, tt.docker, countNodeSubstrate(hcl, "docker"))
			require.Equal(t, tt.firecracker, countNodeSubstrate(hcl, "firecracker"))
			require.Equal(t, tt.libvirt, countNodeSubstrate(hcl, "libvirt"))
			require.Contains(t, string(hcl), `source = "python:3.13-alpine"`)
			initRaw, err := os.ReadFile(filepath.Join(root, metadata.Initialization))
			require.NoError(t, err)
			require.Contains(t, string(initRaw), "purpose: canary")
			require.Contains(t, string(initRaw), "node: "+tt.canaryNode)
			playbook, err := os.ReadFile(filepath.Join(root, "initialization", "playbook.yaml"))
			require.NoError(t, err)
			require.Contains(t, string(playbook), "ansible.builtin.file:")
			require.Contains(t, string(playbook), "path: /opt/cyberfield")
			if tt.name == "trial-mixed" {
				require.NotContains(t, string(hcl), `env("SYSBOX_KERNEL")`)
				require.NotContains(t, string(hcl), `env("SYSBOX_ROOTFS")`)
				require.NotContains(t, string(hcl), `env("SYSBOX_QCOW2")`)
			}
			_, err = os.Stat(filepath.Join(root, "verification", "services.yaml"))
			require.NoError(t, err)
		})
	}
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
