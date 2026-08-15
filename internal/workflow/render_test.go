package workflow

import (
	"fmt"
	"net"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func TestRenderInstanceRevisionUsesSandboxOrdinalCIDR(t *testing.T) {
	rev, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`cidr = "${CYBERFIELD_INSTANCE_CIDR}" web = "${CYBERFIELD_INSTANCE_IP}" dns = "${CYBERFIELD_INSTANCE_IP_20}"`))
	require.NoError(t, err)
	rendered, err := RenderInstanceRevision(rev, "campus-001")
	require.NoError(t, err)
	require.Equal(t, `cidr = "10.66.202.0/24" web = "10.66.202.10/24" dns = "10.66.202.20/24"`, string(rendered.Content()))
	require.NotEqual(t, rev.Digest, rendered.Digest)
}

func TestRenderInstanceRevisionSeparatesSameOrdinalAcrossRevisions(t *testing.T) {
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)
	first, err := RenderInstanceRevision(revision, "campus-rev-a-001")
	require.NoError(t, err)
	second, err := RenderInstanceRevision(revision, "campus-rev-b-001")
	require.NoError(t, err)
	require.NotEqual(t, string(first.Content()), string(second.Content()))
}

func TestRenderInstanceRevisionAssignsUniqueCIDRsWithinRevisionCapacity(t *testing.T) {
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)
	seen := make(map[string]struct{}, 254)
	previous := -1
	for ordinal := 1; ordinal <= 254; ordinal++ {
		rendered, renderErr := RenderInstanceRevision(revision, fmt.Sprintf("campus-revision-%03d", ordinal))
		require.NoError(t, renderErr)
		cidr := string(rendered.Content())
		require.NotContains(t, seen, cidr)
		seen[cidr] = struct{}{}
		ip, _, parseErr := net.ParseCIDR(cidr)
		require.NoError(t, parseErr)
		ipv4 := ip.To4()
		index := int(ipv4[1])<<8 | int(ipv4[2])
		if previous >= 0 {
			require.Equal(t, (previous+1)&0xffff, index)
		}
		previous = index
	}
}

func TestRenderInstanceRevisionRejectsInvalidHostPlaceholder(t *testing.T) {
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_INSTANCE_IP_255}`))
	require.NoError(t, err)
	require.ErrorContains(t, ValidateInstanceTemplate(revision), "host")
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
