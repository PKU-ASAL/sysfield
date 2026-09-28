package main

import (
	"net/netip"
	"sync"
	"time"
)

// peer records a validated public key, source address, destinations and expiry.
type peer struct {
	DestinationCIDRs []string
	ExpiresAt        time.Time
	PublicKey        string
	AllowedIPs       []string
	TunnelIP         string
}

// peerStore is the in-memory registry of registered peers. Registration and
// deregistration run on the HTTP server's goroutines, so every access is
// serialized under one mutex. The authoritative WireGuard device state is a
// separate concern; IpcSetOperation serializes itself internally.
type peerStore struct {
	routes map[netip.Addr]peerRoute
	mu     sync.Mutex
	peers  map[string]peer
}

func newPeerStore() *peerStore {
	return &peerStore{peers: make(map[string]peer), routes: make(map[netip.Addr]peerRoute)}
}

// upsert registers p, replacing any prior record with the same public key.
func (s *peerStore) upsert(p peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.peers[p.PublicKey]; ok {
		if ip, err := netip.ParseAddr(old.TunnelIP); err == nil {
			delete(s.routes, ip)
		}
	}
	s.peers[p.PublicKey] = p
	if ip, err := netip.ParseAddr(p.TunnelIP); err == nil {
		entry := peerRoute{key: p.PublicKey, expires: p.ExpiresAt}
		for _, raw := range p.DestinationCIDRs {
			if prefix, e := netip.ParsePrefix(raw); e == nil {
				entry.destinations = append(entry.destinations, prefix)
			}
		}
		s.routes[ip] = entry
	}
}

// remove deletes the peer and reports whether it was present.
func (s *peerStore) remove(publicKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[publicKey]; !ok {
		return false
	}
	if ip, err := netip.ParseAddr(s.peers[publicKey].TunnelIP); err == nil {
		delete(s.routes, ip)
	}
	delete(s.peers, publicKey)
	return true
}

// get returns the peer and whether it exists.
func (s *peerStore) get(publicKey string) (peer, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.peers[publicKey]
	return p, ok
}

type peerRoute struct {
	key          string
	destinations []netip.Prefix
	expires      time.Time
}

func (s *peerStore) owner(ip netip.Addr) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.routes[ip].key
}
func (s *peerStore) allows(source, destination netip.Addr, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	route, ok := s.routes[source]
	if !ok || !now.Before(route.expires) {
		return false
	}
	for _, prefix := range route.destinations {
		if prefix.Contains(destination) {
			return true
		}
	}
	return false
}
