package ingress

import (
	"net/netip"
	"strings"
	"testing"
)

func TestGenerateKeyPairAndProfile(t *testing.T) {
	k, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if k.PrivateKey == "" || k.PublicKey == "" || k.Fingerprint == "" {
		t.Fatal("missing key material")
	}
	profile, err := RenderProfile(ProfileInput{PrivateKey: k.PrivateKey, GatewayPublicKey: k.PublicKey, Endpoint: "vpn.example:51820", ClientAddress: netip.MustParseAddr("10.250.0.2"), SandboxCIDR: netip.MustParsePrefix("10.122.7.0/24")})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(profile, "AllowedIPs = 10.122.7.0/24") {
		t.Fatal(profile)
	}
}
