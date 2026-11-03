package main

import (
	"encoding/binary"
	"github.com/stretchr/testify/require"
	"golang.zx2c4.com/wireguard/tun"
	"net/netip"
	"testing"
	"time"
)

type recordingTUN struct {
	tun.Device
	packets  [][]byte
	incoming [][]byte
}

func (r *recordingTUN) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	for i, p := range r.incoming {
		copy(bufs[i][offset:], p)
		sizes[i] = len(p)
	}
	return len(r.incoming), nil
}

func TestFilteredTUNBlocksReturnTrafficAfterRevocationAndExpiry(t *testing.T) {
	store := newPeerStore()
	store.upsert(peer{PublicKey: "a", TunnelIP: "100.64.0.2", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)})
	target := &recordingTUN{incoming: [][]byte{ipv4Packet("10.204.2.10", "100.64.0.2", 0), ipv4Packet("10.204.1.10", "100.64.0.2", 0)}}
	dev := &filteredTUN{Device: target, peers: store}
	bufs := [][]byte{make([]byte, 64), make([]byte, 64)}
	sizes := make([]int, 2)
	n, err := dev.Read(bufs, sizes, 16)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, target.incoming[1], bufs[0][16:16+sizes[0]])
	store.remove("a")
	n, err = dev.Read(bufs, sizes, 16)
	require.NoError(t, err)
	require.Zero(t, n)
	store.upsert(peer{PublicKey: "a", TunnelIP: "100.64.0.2", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(-time.Second)})
	n, err = dev.Read(bufs, sizes, 16)
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestFilteredTUNRejectsIPv4Options(t *testing.T) {
	store := newPeerStore()
	store.upsert(peer{PublicKey: "a", TunnelIP: "100.64.0.2", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)})
	packet := append(ipv4Packet("100.64.0.2", "10.204.1.10", 0), 1, 1, 1, 1)
	packet[0] = 0x46
	binary.BigEndian.PutUint16(packet[2:], 24)
	target := &recordingTUN{}
	dev := &filteredTUN{Device: target, peers: store}
	_, err := dev.Write([][]byte{packet}, 0)
	require.NoError(t, err)
	require.Empty(t, target.packets)
}

func (r *recordingTUN) Write(bufs [][]byte, offset int) (int, error) {
	for _, b := range bufs {
		r.packets = append(r.packets, append([]byte(nil), b[offset:]...))
	}
	return len(bufs), nil
}
func ipv4Packet(src, dst string, offset int) []byte {
	b := make([]byte, offset+20)
	b[offset] = 0x45
	binary.BigEndian.PutUint16(b[offset+2:], 20)
	copy(b[offset+12:], netip.MustParseAddr(src).AsSlice())
	copy(b[offset+16:], netip.MustParseAddr(dst).AsSlice())
	return b
}
func TestFilteredTUNDropsOtherDestinationsUnknownSourcesAndExpiredPeers(t *testing.T) {
	store := newPeerStore()
	store.upsert(peer{PublicKey: "a", TunnelIP: "100.64.0.2", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)})
	store.upsert(peer{PublicKey: "b", TunnelIP: "100.64.0.3", DestinationCIDRs: []string{"10.204.2.0/24"}, ExpiresAt: time.Now().Add(-time.Second)})
	target := &recordingTUN{}
	device := &filteredTUN{Device: target, peers: store}
	good := ipv4Packet("100.64.0.2", "10.204.1.10", 16)
	packets := [][]byte{good, ipv4Packet("100.64.0.2", "10.204.2.10", 16), ipv4Packet("100.64.0.3", "10.204.2.10", 16), ipv4Packet("100.64.0.4", "10.204.1.10", 16), ipv4Packet("100.64.0.2", "100.64.0.1", 16), {1, 2}}
	_, err := device.Write(packets, 16)
	require.NoError(t, err)
	require.Equal(t, [][]byte{good[16:]}, target.packets)
	store.remove("a")
	_, err = device.Write([][]byte{good}, 16)
	require.NoError(t, err)
	require.Len(t, target.packets, 1, "revoked peer must be denied")
}
