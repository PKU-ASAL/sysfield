package access

import (
	"crypto/ecdh"
	"encoding/base64"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNewProfileReturnsWireGuardKeypair pins the one property that makes the
// credential usable as a WireGuard identity: the generated public key is the
// X25519 public key of the generated private key, both 32 raw bytes before
// base64. A mismatched pair would let the data plane advertise a public key
// that does not correspond to the private key the team holds.
func TestNewProfileReturnsWireGuardKeypair(t *testing.T) {
	profile, err := NewProfile("100.64.0.7", []string{"10.0.1.0/24"})
	require.NoError(t, err)

	rawPriv, err := base64.StdEncoding.DecodeString(profile.PeerPrivateKey)
	require.NoError(t, err)
	require.Len(t, rawPriv, 32)

	rawPub, err := base64.StdEncoding.DecodeString(profile.PeerPublicKey)
	require.NoError(t, err)
	require.Len(t, rawPub, 32)

	privateKey, err := ecdh.X25519().NewPrivateKey(rawPriv)
	require.NoError(t, err)
	require.Equal(t, rawPub, privateKey.PublicKey().Bytes())

	require.Equal(t, "100.64.0.7", profile.TunnelIP)
	require.Equal(t, []string{"10.0.1.0/24"}, profile.AllowedIPs)
}

// TestNewProfileProducesDistinctKeypairs checks that two calls never share a
// keypair — a reused key across two teams would let one team impersonate the
// other in the data plane.
func TestNewProfileProducesDistinctKeypairs(t *testing.T) {
	a, err := NewProfile("100.64.0.7", nil)
	require.NoError(t, err)
	b, err := NewProfile("100.64.0.8", nil)
	require.NoError(t, err)

	require.NotEqual(t, a.PeerPrivateKey, b.PeerPrivateKey)
	require.NotEqual(t, a.PeerPublicKey, b.PeerPublicKey)
}

// TestNewProfileDoesNotAliasAllowedIPs guards the caller's slice from being
// captured by reference — the profile should own its copy.
func TestNewProfileDoesNotAliasAllowedIPs(t *testing.T) {
	allowed := []string{"10.0.1.0/24"}
	profile, err := NewProfile("100.64.0.7", allowed)
	require.NoError(t, err)

	allowed[0] = "192.168.0.0/24"
	require.Equal(t, []string{"10.0.1.0/24"}, profile.AllowedIPs)
}

// TestNewProfileEmptyAllowedIPsIsNonNull pins the JSON shape: a credential with
// no allowed IPs must serialize as an empty array, never null.
func TestNewProfileEmptyAllowedIPsIsNonNull(t *testing.T) {
	profile, err := NewProfile("100.64.0.7", nil)
	require.NoError(t, err)
	require.NotNil(t, profile.AllowedIPs)
	require.Len(t, profile.AllowedIPs, 0)
}

func TestDeriveAllowedIPsMasksToCommon24(t *testing.T) {
	addrs := []string{"10.0.1.10", "10.0.1.11", "10.0.1.250"}
	require.Equal(t, []string{"10.0.1.0/24"}, DeriveAllowedIPs(addrs))
}

func TestDeriveAllowedIPsReturnsOneCidrPerSubnetSorted(t *testing.T) {
	addrs := []string{"10.0.2.5", "10.0.1.5", "10.0.2.9"}
	require.Equal(t, []string{"10.0.1.0/24", "10.0.2.0/24"}, DeriveAllowedIPs(addrs))
}

func TestDeriveAllowedIPsIgnoresNonIPv4(t *testing.T) {
	addrs := []string{"10.0.1.10", "not-an-ip", "fe80::1", ""}
	require.Equal(t, []string{"10.0.1.0/24"}, DeriveAllowedIPs(addrs))
}

func TestDeriveAllowedIPsEmptyInput(t *testing.T) {
	require.Equal(t, []string{}, DeriveAllowedIPs(nil))
	require.Equal(t, []string{}, DeriveAllowedIPs([]string{"garbage"}))
}

func TestDeriveTunnelIPIsDeterministicAndInRange(t *testing.T) {
	a := DeriveTunnelIP("assign-abc")
	b := DeriveTunnelIP("assign-abc")
	require.Equal(t, a, b)

	addr, err := netip.ParseAddr(a)
	require.NoError(t, err)
	require.True(t, addr.Is4())
	host := addr.As4()[3]
	require.GreaterOrEqual(t, host, uint8(2), "host part must skip .1, the overlay gateway")
	require.LessOrEqual(t, host, uint8(254), "host part must skip .255, the broadcast address")
}
