package scenario

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRenderInstanceRevisionUsesLeasedCIDR(t *testing.T) {
	rev, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`cidr = "${CYBERFIELD_INSTANCE_CIDR}" web = "${CYBERFIELD_INSTANCE_IP}" dns = "${CYBERFIELD_INSTANCE_IP_20}" source = "${CYBERFIELD_INSTANCE_HOST_20}/32"`))
	require.NoError(t, err)
	rendered, err := RenderInstanceRevision(rev, netip.MustParsePrefix("10.23.41.0/24"))
	require.NoError(t, err)
	require.Equal(t, `cidr = "10.23.41.0/24" web = "10.23.41.10/24" dns = "10.23.41.20/24" source = "10.23.41.20/32"`, string(rendered.Content()))
	require.NotEqual(t, rev.Digest, rendered.Digest)
}

func TestValidateInstanceTemplateAcceptsHostAddressPlaceholder(t *testing.T) {
	revision, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_INSTANCE_HOST_254}`))
	require.NoError(t, err)
	require.NoError(t, ValidateInstanceTemplate(revision))
}

func TestRenderInstanceRevisionUsesInjectedCIDR(t *testing.T) {
	revision, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)
	first, err := RenderInstanceRevision(revision, netip.MustParsePrefix("10.1.1.0/24"))
	require.NoError(t, err)
	second, err := RenderInstanceRevision(revision, netip.MustParsePrefix("10.1.2.0/24"))
	require.NoError(t, err)
	require.NotEqual(t, string(first.Content()), string(second.Content()))
}

func TestRenderInstanceRevisionRejectsInvalidPrefix(t *testing.T) {
	revision, _ := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	_, err := RenderInstanceRevision(revision, netip.MustParsePrefix("10.1.1.0/25"))
	require.ErrorContains(t, err, "IPv4 /24")
}

func TestRenderInstanceRevisionRejectsInvalidHostPlaceholder(t *testing.T) {
	revision, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_INSTANCE_IP_255}`))
	require.NoError(t, err)
	require.ErrorContains(t, ValidateInstanceTemplate(revision), "host")
}

func TestRenderInstanceRevisionRejectsUnsafeTemplatesAndOrdinals(t *testing.T) {
	without, _ := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("network"))
	err := ValidateInstanceTemplate(without)
	require.ErrorContains(t, err, "placeholder")

	unresolved, _ := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_OTHER}`))
	_, err = RenderInstanceRevision(unresolved, netip.MustParsePrefix("10.1.1.0/24"))
	require.ErrorContains(t, err, "unresolved")

	valid, _ := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	_, err = RenderInstanceRevision(valid, netip.MustParsePrefix("2001:db8::/24"))
	require.ErrorContains(t, err, "IPv4 /24")
}

func TestValidateInstanceTemplateRejectsUnknownCyberFieldToken(t *testing.T) {
	revision, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_UNKNOWN}`))
	require.NoError(t, err)
	require.ErrorContains(t, ValidateInstanceTemplate(revision), "unsupported")
}
