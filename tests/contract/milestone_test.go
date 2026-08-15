package contract_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestMilestoneCampusBundleHasRealServicesAndOneCanary(t *testing.T) {
	root := filepath.Join("..", "..", "scenarios", "campus-easy")
	topology := readFixture(t, filepath.Join(root, "topology.hcl"))
	require.Contains(t, topology, `${CYBERFIELD_INSTANCE_CIDR}`)
	require.Contains(t, topology, `resource "sysbox_node" "web"`)
	require.Contains(t, topology, `resource "sysbox_node" "dns"`)
	require.Contains(t, topology, "docker.1ms.run/library/python@sha256:db3ff2e1800a8581e2c48a27c3995339d47bdf046da21c7627accd3d51053a93")
	require.Contains(t, topology, `entrypoint = ["python3"]`)
	require.Contains(t, topology, `["-m", "http.server", "80", "--directory", "/srv/www"]`)
	require.Contains(t, topology, "dnsmasq")

	var manifest struct {
		Values []struct {
			Purpose string `yaml:"purpose"`
		} `yaml:"values"`
		Verifications []struct {
			Key  string `yaml:"key"`
			Type string `yaml:"type"`
			Node string `yaml:"node"`
		} `yaml:"verifications"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(readFixture(t, filepath.Join(root, "initialize", "manifest.yaml"))), &manifest))
	canaries := 0
	for _, value := range manifest.Values {
		if value.Purpose == "canary" {
			canaries++
		}
	}
	require.Equal(t, 1, canaries)
	require.Len(t, manifest.Verifications, 1)
	require.Equal(t, "command_digest", manifest.Verifications[0].Type)
	require.Equal(t, "web", manifest.Verifications[0].Node)

	playbook := readFixture(t, filepath.Join(root, "initialize", "playbook.yaml"))
	require.Contains(t, playbook, "hosts: web")
	require.Contains(t, playbook, "no_log: true")
	require.Contains(t, playbook, "state: directory")
	require.Contains(t, playbook, "dest: /srv/www/canary")
	require.NotContains(t, playbook, "hosts: all")
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.False(t, strings.ContainsRune(string(raw), 0))
	return string(raw)
}
