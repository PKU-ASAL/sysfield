package access

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWgConfigSerializesInterfaceAndPeer(t *testing.T) {
	got := wgConfig(
		"peer-priv-key",
		"100.64.0.7",
		"server-pub-key",
		[]string{"10.0.1.0/24"},
		"10.0.0.1:51820",
	)

	require.Equal(t, `[Interface]
PrivateKey = peer-priv-key
Address = 100.64.0.7/32
Table = 51820
PostUp = ip rule add to 10.0.1.0/24 table 51820
PostDown = ip rule delete to 10.0.1.0/24 table 51820

[Peer]
PublicKey = server-pub-key
AllowedIPs = 10.0.1.0/24
Endpoint = 10.0.0.1:51820
`, got)
}

func TestWgConfigJoinsMultipleAllowedIPs(t *testing.T) {
	got := wgConfig(
		"priv",
		"100.64.0.7",
		"server",
		[]string{"10.0.1.0/24", "10.0.2.0/24"},
		"10.0.0.1:51820",
	)

	require.Contains(t, got, "AllowedIPs = 10.0.1.0/24, 10.0.2.0/24\n")
}

func TestWgConfigSerializesEmptyAllowedIPsAsBlank(t *testing.T) {
	got := wgConfig("priv", "100.64.0.7", "server", nil, "10.0.0.1:51820")

	require.Contains(t, got, "AllowedIPs = \n")
}
