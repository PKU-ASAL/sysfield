package access

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// ErrRandomSourceFailed reports that crypto/rand could not supply entropy.
// NewProfile fails loudly rather than falling back to a weaker source, because
// a keypair generated from a predictable source would let anyone impersonate
// the team in the data plane.
var ErrRandomSourceFailed = errors.New("access: crypto/rand failed")

// Profile is the structured credential CyberField hands a team. It carries the
// peer's X25519 keys (base64, the exact curve WireGuard uses), the environment
// network the peer is allowed to reach, and the team's own tunnel address. It
// is deliberately NOT a wg-quick config string: serializing a config and
// registering the peer with a live endpoint is the data plane's job (C3b), not
// this package's.
type Profile struct {
	PeerPrivateKey string
	PeerPublicKey  string
	AllowedIPs     []string
	TunnelIP       string
}

// NewProfile generates a fresh X25519 keypair via crypto/ecdh and assembles a
// structured credential from it. allowedIPs is the environment network(s) the
// peer may reach (see DeriveAllowedIPs); tunnelIP is the team's own address in
// the WireGuard overlay.
func NewProfile(tunnelIP string, allowedIPs []string) (Profile, error) {
	privateKey, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return Profile{}, fmt.Errorf("%w: %v", ErrRandomSourceFailed, err)
	}

	return Profile{
		PeerPrivateKey: base64.StdEncoding.EncodeToString(privateKey.Bytes()),
		PeerPublicKey:  base64.StdEncoding.EncodeToString(privateKey.PublicKey().Bytes()),
		AllowedIPs:     append([]string{}, allowedIPs...),
		TunnelIP:       tunnelIP,
	}, nil
}

// DeriveAllowedIPs derives the environment's network from the topology's node
// addresses. The assumption is that a CyberField environment is one IPv4 /24:
// each node address is masked to its /24 and the distinct resulting networks
// are returned, sorted, so a single-subnet environment yields exactly one CIDR
// and a multi-subnet one yields one per subnet. Addresses that are not valid
// IPv4 are ignored rather than failing the whole derivation.
func DeriveAllowedIPs(nodeAddrs []string) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, 1)
	for _, raw := range nodeAddrs {
		addr, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil || !addr.Is4() {
			continue
		}
		cidr := netip.PrefixFrom(addr, 24).Masked().String()
		if _, ok := seen[cidr]; ok {
			continue
		}
		seen[cidr] = struct{}{}
		out = append(out, cidr)
	}
	sort.Strings(out)
	return out
}
