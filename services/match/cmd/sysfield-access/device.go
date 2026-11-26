package main

import (
	"fmt"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
)

// tunName is the interface this process owns. It starts at the historical
// default and is replaced by run() with the validated SYSFIELD_WG_TUN_NAME, so
// the routing helpers below keep reading one name and a deployment can move off
// a cfwg0 another instance already owns.
var tunName = defaultTUNName

const (
	// tunMTU leaves headroom for the outer UDP/IP encapsulation so the inner
	// tunnel does not fragment at the host's default 1500-byte MTU.
	tunMTU = 1420
	// logPrefix prefixes every wireguard-go log line so it is attributable to
	// the data plane in a shared log stream.
	logPrefix = "cfwg: "
)

// newDevice builds the WireGuard device: a TUN interface, a default UDP bind,
// and the wireguard-go device around them. The caller then applies the UAPI
// device config (private key + listen port), brings it up, and closes it on
// shutdown.
//
// This is the only place the process needs privilege: creating the TUN device
// requires /dev/net/tun and CAP_NET_ADMIN, and reaching peers requires host
// networking. Those are the compose service's concern (C3b-2), not this code's.
func newDevice(peers *peerStore) (wgDevice, error) {
	tunDevice, err := tun.CreateTUN(tunName, tunMTU)
	if err != nil {
		return nil, fmt.Errorf("create TUN %q: %w", tunName, err)
	}
	bind := conn.NewDefaultBind()
	logger := device.NewLogger(device.LogLevelError, logPrefix)
	return device.NewDevice(&filteredTUN{Device: tunDevice, peers: peers}, bind, logger), nil
}
