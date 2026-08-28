package scenario

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateTopologyNetworks(t *testing.T) {
	pool := netip.MustParsePrefix("10.0.0.0/8")
	t.Run("static and dynamic", func(t *testing.T) {
		r, err := ValidateTopologyNetworks([]byte(`resource "sysbox_network" "campus" { cidr = "${CYBERFIELD_INSTANCE_CIDR}" }
resource "sysbox_network" "mgmt" { cidr = "172.30.0.0/24" }`), pool, nil)
		require.NoError(t, err)
		require.True(t, r.Dynamic)
		require.Len(t, r.Static, 1)
	})
	t.Run("pool overlap", func(t *testing.T) {
		_, err := ValidateTopologyNetworks([]byte(`resource "sysbox_network" "x" { cidr = "10.2.0.0/16" }`), pool, nil)
		require.Error(t, err)
	})
	t.Run("reserved carve-out inside pool", func(t *testing.T) {
		r, err := ValidateTopologyNetworks([]byte(`resource "sysbox_network" "campus" { cidr = "${CYBERFIELD_INSTANCE_CIDR}" }`), pool, []netip.Prefix{
			netip.MustParsePrefix("10.250.0.0/24"),
		})
		require.NoError(t, err)
		require.True(t, r.Dynamic)
	})
	t.Run("unsupported expression", func(t *testing.T) {
		_, err := ValidateTopologyNetworks([]byte(`variable "x" { default = "172.1.0.0/24" }
resource "sysbox_network" "x" { cidr = var.x }`), pool, nil)
		require.Error(t, err)
	})
	t.Run("ignores provider blocks in real topology", func(t *testing.T) {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", "assets", "scenarios", "test-small", "topology.hcl"))
		require.NoError(t, err)
		r, err := ValidateTopologyNetworks(raw, pool, nil)
		require.NoError(t, err)
		require.True(t, r.Dynamic)
	})
	t.Run("rejects duplicate dynamic networks", func(t *testing.T) {
		_, err := ValidateTopologyNetworks([]byte(`resource "sysbox_network" "a" { cidr = "${CYBERFIELD_INSTANCE_CIDR}" }
resource "sysbox_network" "b" { cidr = "${CYBERFIELD_INSTANCE_CIDR}" }`), pool, nil)
		require.Error(t, err)
	})
}
