package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPeerStoreUpsertAndGet(t *testing.T) {
	s := newPeerStore()
	p := peer{PublicKey: "k", AllowedIPs: []string{"10.0.0.0/24"}, TunnelIP: "100.64.0.2"}

	s.upsert(p)
	got, ok := s.get("k")
	require.True(t, ok)
	require.Equal(t, p, got)

	// Upsert replaces the prior record rather than merging with it.
	p2 := peer{PublicKey: "k", AllowedIPs: []string{"10.0.1.0/24"}, TunnelIP: "100.64.0.3"}
	s.upsert(p2)
	got, ok = s.get("k")
	require.True(t, ok)
	require.Equal(t, p2, got)
}

func TestPeerStoreRemoveIdempotent(t *testing.T) {
	s := newPeerStore()
	s.upsert(peer{PublicKey: "k"})

	require.True(t, s.remove("k"))
	require.False(t, s.remove("k")) // absent now
	require.False(t, s.remove("other"))
}
