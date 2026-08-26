package scenario

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseTopologyLogicalNodesUsesHCLSyntaxTree(t *testing.T) {
	raw := []byte(`# resource "sysbox_node" "commented" {}
locals {
  example = "resource \"sysbox_node\" \"inside_string\" {}"
}
resource "sysbox_network" "lan" {
  cidr = "10.42.0.0/24"
}
resource "sysbox_node" "web" {}
resource "sysbox_router" "gateway" {}
`)

	nodes, err := ParseTopologyLogicalNodes(raw)
	require.NoError(t, err)
	require.Equal(t, []string{"web", "gateway"}, nodes)
}

func TestParseTopologyLogicalNodesRejectsInvalidHCL(t *testing.T) {
	_, err := ParseTopologyLogicalNodes([]byte(`resource "sysbox_node" "web" {`))
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
}
