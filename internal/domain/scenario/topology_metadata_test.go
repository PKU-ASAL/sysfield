package scenario

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateTopologyMetadataAcceptsSafeProjection(t *testing.T) {
	raw := []byte(`
version: 1
nodes:
  - id: edge
    label: Campus Gateway
    kind: gateway
    zone: ingress
  - id: portal
    label: Legacy Portal
    kind: web
    zone: dmz
links:
  - id: edge-portal
    source: edge
    target: portal
`)
	metadata, err := ValidateTopologyMetadata(raw, []string{"edge", "portal"})
	require.NoError(t, err)
	require.Len(t, metadata.Nodes, 2)
	require.Equal(t, "edge-portal", metadata.Links[0].ID)
}

func TestValidateTopologyMetadataRejectsDuplicateNodes(t *testing.T) {
	raw := []byte(`
version: 1
nodes:
  - id: edge
    label: Gateway
    kind: gateway
    zone: ingress
  - id: edge
    label: Shadow
    kind: web
    zone: dmz
links: []
`)
	_, err := ValidateTopologyMetadata(raw, []string{"edge"})
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
}

func TestValidateTopologyMetadataRejectsUnknownLinks(t *testing.T) {
	raw := []byte(`
version: 1
nodes:
  - id: edge
    label: Gateway
    kind: gateway
    zone: ingress
links:
  - id: edge-cache
    source: edge
    target: cache
`)
	_, err := ValidateTopologyMetadata(raw, []string{"edge"})
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
}

func TestValidateTopologyMetadataRejectsSensitiveUnknownFields(t *testing.T) {
	raw := []byte(`
version: 1
nodes:
  - id: edge
    label: Gateway
    kind: gateway
    zone: ingress
    cve: CVE-2022-0000
links: []
`)
	_, err := ValidateTopologyMetadata(raw, []string{"edge"})
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
}
