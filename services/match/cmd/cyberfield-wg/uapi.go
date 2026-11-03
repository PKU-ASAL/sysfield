package main

import (
	"fmt"
	"strings"
)

// The WireGuard UAPI "set" protocol is a stream of key=value lines terminated
// by a blank line (https://www.wireguard.com/xplatform/#configuration-protocol).
// These builders turn data-plane inputs into exactly that stream so they can
// be unit-tested without a TUN device. Note the keys are hex in UAPI even
// though the public key travels as base64 at the HTTP boundary.
//
//   private_key=<64 hex chars>       set once, at startup
//   listen_port=<uint16>             UDP port the device binds
//   public_key=<64 hex chars>        per peer
//   replace_allowed_ips=true         per peer, resets that peer's routes
//   allowed_ip=<cidr>                per peer, repeatable
//   remove=true                      per peer, removes it

// deviceConfig builds the one-time device setup: the private key (hex) and the
// UDP listen port that makes the advertised endpoint actually reachable.
func deviceConfig(privateKeyHex string, listenPort uint16) string {
	var b strings.Builder
	fmt.Fprintf(&b, "private_key=%s\n", privateKeyHex)
	if listenPort != 0 {
		fmt.Fprintf(&b, "listen_port=%d\n", listenPort)
	}
	return b.String()
}

// peerConfig builds the payload that registers or updates one peer.
// replace_allowed_ips makes registration idempotent: re-registering a peer
// whose allowed IPs shrank or changed does not leave stale routes behind.
func peerConfig(publicKeyHex string, allowedIPs []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "public_key=%s\n", publicKeyHex)
	b.WriteString("replace_allowed_ips=true\n")
	for _, ip := range allowedIPs {
		fmt.Fprintf(&b, "allowed_ip=%s\n", ip)
	}
	return b.String()
}

// removePeerConfig builds the payload that removes one peer.
func removePeerConfig(publicKeyHex string) string {
	return fmt.Sprintf("public_key=%s\nremove=true\n", publicKeyHex)
}
