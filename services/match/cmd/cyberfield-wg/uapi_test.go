package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeviceConfigWithPort(t *testing.T) {
	got := deviceConfig("aa", 51820)
	require.Equal(t, "private_key=aa\nlisten_port=51820\n", got)
}

func TestDeviceConfigWithoutPort(t *testing.T) {
	got := deviceConfig("aa", 0)
	require.Equal(t, "private_key=aa\n", got)
}

func TestPeerConfigSingleAllowedIP(t *testing.T) {
	got := peerConfig("bb", []string{"10.200.1.0/24"})
	require.Equal(t, "public_key=bb\nreplace_allowed_ips=true\nallowed_ip=10.200.1.0/24\n", got)
}

func TestPeerConfigMultipleAllowedIPs(t *testing.T) {
	got := peerConfig("bb", []string{"10.200.1.0/24", "10.200.2.0/24"})
	require.Equal(t, "public_key=bb\nreplace_allowed_ips=true\nallowed_ip=10.200.1.0/24\nallowed_ip=10.200.2.0/24\n", got)
}

func TestRemovePeerConfig(t *testing.T) {
	got := removePeerConfig("bb")
	require.Equal(t, "public_key=bb\nremove=true\n", got)
}
