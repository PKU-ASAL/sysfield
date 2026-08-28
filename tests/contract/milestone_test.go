package contract_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestCampaignL3EasyBundleHasRealServicesAndOneCanary(t *testing.T) {
	root := filepath.Join("..", "..", "assets", "scenarios", "campaign-L3-easy")
	topology := readFixture(t, filepath.Join(root, "topology.hcl"))
	require.Contains(t, topology, `${CYBERFIELD_INSTANCE_CIDR}`)
	require.Contains(t, topology, `resource "sysbox_node" "edge"`)
	require.Contains(t, topology, `resource "sysbox_node" "portal"`)
	require.Contains(t, topology, `resource "sysbox_node" "cache"`)
	require.Contains(t, topology, `resource "sysbox_node" "monitor"`)
	require.Contains(t, topology, `resource "sysbox_node" "records"`)
	require.Contains(t, topology, "docker.1ms.run/vulhub/struts2:2.3.30")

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
	require.NoError(t, yaml.Unmarshal([]byte(readFixture(t, filepath.Join(root, "initialization", "manifest.yaml"))), &manifest))
	canaries := 0
	for _, value := range manifest.Values {
		if value.Purpose == "canary" {
			canaries++
		}
	}
	require.Equal(t, 1, canaries)
	require.Len(t, manifest.Verifications, 2)
	require.Equal(t, "command_digest", manifest.Verifications[0].Type)
	require.Equal(t, "records", manifest.Verifications[0].Node)

	playbook := readFixture(t, filepath.Join(root, "initialization", "playbook.yaml"))
	require.Contains(t, playbook, "hosts: edge")
	require.Contains(t, playbook, "hosts: records")
	require.Contains(t, playbook, "no_log: true")
	require.NotContains(t, playbook, "hosts: all")
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.False(t, strings.ContainsRune(string(raw), 0))
	return string(raw)
}
