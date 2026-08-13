package workflow

import (
	"testing"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func TestRenderInstanceRevisionUsesSandboxOrdinalCIDR(t *testing.T) {
	rev, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`cidr = "${CYBERFIELD_INSTANCE_CIDR}"`))
	require.NoError(t, err)
	rendered, err := RenderInstanceRevision(rev, "campus-001")
	require.NoError(t, err)
	require.Equal(t, `cidr = "10.200.1.0/24"`, string(rendered.Content()))
	require.NotEqual(t, rev.Digest, rendered.Digest)
}

func TestRenderInstanceRevisionRejectsUnsafeTemplatesAndOrdinals(t *testing.T) {
	without, _ := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("network"))
	err := ValidateInstanceTemplate(without)
	require.ErrorContains(t, err, "placeholder")

	unresolved, _ := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_OTHER}`))
	_, err = RenderInstanceRevision(unresolved, "campus-001")
	require.ErrorContains(t, err, "unresolved")

	valid, _ := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	_, err = RenderInstanceRevision(valid, "campus-255")
	require.ErrorContains(t, err, "ordinal")
}

func TestValidateInstanceTemplateRejectsUnknownCyberFieldToken(t *testing.T) {
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_UNKNOWN}`))
	require.NoError(t, err)
	require.ErrorContains(t, ValidateInstanceTemplate(revision), "unsupported")
}
