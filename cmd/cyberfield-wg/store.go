package main

import "sync"

// peer is the data plane's record of one registered peer. PublicKey is the
// canonical WireGuard base64 form and the store's key. TunnelIP is accepted for
// contract compatibility and reserved for the routing slice; the C3b-1 data
// plane does not yet consume it.
type peer struct {
	PublicKey  string
	AllowedIPs []string
	TunnelIP   string
}

// peerStore is the in-memory registry of registered peers. Registration and
// deregistration run on the HTTP server's goroutines, so every access is
// serialized under one mutex. The authoritative WireGuard device state is a
// separate concern; IpcSetOperation serializes itself internally.
type peerStore struct {
	mu    sync.Mutex
	peers map[string]peer
}

func newPeerStore() *peerStore {
	return &peerStore{peers: make(map[string]peer)}
}

// upsert registers p, replacing any prior record with the same public key.
func (s *peerStore) upsert(p peer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peers[p.PublicKey] = p
}

// remove deletes the peer and reports whether it was present.
func (s *peerStore) remove(publicKey string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.peers[publicKey]; !ok {
		return false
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
