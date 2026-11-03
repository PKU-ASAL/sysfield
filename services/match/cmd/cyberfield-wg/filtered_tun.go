package main

import (
	"encoding/binary"
	"net/netip"
	"time"

	"golang.zx2c4.com/wireguard/tun"
)

// filteredTUN applies the same source/destination/expiry policy in both
// directions. It surrounds the host TUN after decryption and before encryption.
type filteredTUN struct {
	tun.Device
	peers *peerStore
}

// IPv6 and IPv4 options are unsupported: source-routing options must never let
// the host forward an admitted packet somewhere other than its checked target.
func packetAddresses(p []byte) (netip.Addr, netip.Addr, bool) {
	if len(p) < 20 || p[0] != 0x45 {
		return netip.Addr{}, netip.Addr{}, false
	}
	size := int(binary.BigEndian.Uint16(p[2:4]))
	if size < 20 || size > len(p) {
		return netip.Addr{}, netip.Addr{}, false
	}
	src := netip.AddrFrom4([4]byte{p[12], p[13], p[14], p[15]})
	dst := netip.AddrFrom4([4]byte{p[16], p[17], p[18], p[19]})
	return src, dst, true
}

func (t *filteredTUN) Write(bufs [][]byte, offset int) (int, error) {
	accepted := make([][]byte, 0, len(bufs))
	now := time.Now()
	for _, b := range bufs {
		if offset < 0 || offset > len(b) {
			continue
		}
		src, dst, ok := packetAddresses(b[offset:])
		if ok && t.peers.allows(src, dst, now) {
			accepted = append(accepted, b)
		}
	}
	if len(accepted) == 0 {
		return len(bufs), nil
	}
	n, err := t.Device.Write(accepted, offset)
	return n + len(bufs) - len(accepted), err
}

func (t *filteredTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	n, err := t.Device.Read(bufs, sizes, offset)
	kept := 0
	now := time.Now()
	for i := 0; i < n; i++ {
		if offset < 0 || sizes[i] < 0 || offset > len(bufs[i]) || sizes[i] > len(bufs[i])-offset {
			continue
		}
		packet := bufs[i][offset : offset+sizes[i]]
		src, dst, ok := packetAddresses(packet)
		if !ok || !t.peers.allows(dst, src, now) {
			continue
		}
		// The caller associates each buffer with a queued element: copy, do not swap.
		if len(bufs[kept])-offset < len(packet) {
			continue
		}
		if kept != i {
			copy(bufs[kept][offset:], packet)
		}
		sizes[kept] = sizes[i]
		kept++
	}
	return kept, err
}
