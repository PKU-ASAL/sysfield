package access

import (
	"fmt"
	"strings"
)

// wgConfig serializes the complete wg-quick config a team pastes into its own
// WireGuard client. It is a pure function — no IO, no context — so the exact
// output is pinned by unit tests without a data plane. The [Interface] section
// is the team's own credential (the keypair core/access minted); the [Peer]
// section points at the data plane's identity and the environment networks the
// team may reach.
func wgConfig(peerPrivateKey, tunnelIP, serverPublicKey string, allowedIPs []string, endpoint string) string {
	var routes strings.Builder
	for _, allowedIP := range allowedIPs {
		fmt.Fprintf(&routes, "PostUp = ip rule add to %s table 51820\n", allowedIP)
		fmt.Fprintf(&routes, "PostDown = ip rule delete to %s table 51820\n", allowedIP)
	}
	return fmt.Sprintf(`[Interface]
PrivateKey = %s
Address = %s/32
Table = 51820
%s
[Peer]
PublicKey = %s
AllowedIPs = %s
Endpoint = %s
`, peerPrivateKey, tunnelIP, routes.String(), serverPublicKey, strings.Join(allowedIPs, ", "), endpoint)
}
