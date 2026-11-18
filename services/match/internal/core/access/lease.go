// Package access holds the zero-IO access kernel: the lease record sysfield
// keeps when it grants a team access to its environment, and the structured
// credential (an X25519 keypair plus the environment's network) that lets the
// team reach it. It imports the standard library only, and deliberately has no
// notion of a WireGuard data plane — that is a swappable adapter
// (docs/design/agent-native-and-access.md 第三节).
package access

import "time"

// LeaseState is the two-valued state of a lease. It is deliberately not a
// state machine: a lease is granted and then, optionally, revoked — there is
// no third state and no transition back.
type LeaseState string

const (
	LeaseGranted LeaseState = "granted"
	LeaseRevoked LeaseState = "revoked"
)

// AccessLease is the record sysfield keeps for one grant. PeerID is the
// team's identity in the data plane — the X25519 public key the data plane
// uses to route to this peer. RevokedAt is the zero time while the lease is
// active; State mirrors that projection for callers that do not want to test
// the timestamp.
type AccessLease struct {
	Topology         string
	Worker           string
	GatewayID        string
	GatewayURL       string
	GatewayEndpoint  string
	Generation       int
	TunnelIP         string
	DestinationCIDRs []string
	AssignmentID     string
	PeerID           string
	GrantedAt        time.Time
	ExpiresAt        time.Time
	RevokedAt        time.Time
	DeregisteredAt   time.Time
	State            LeaseState
}

// Revoked reports whether the lease has been revoked.
func (l AccessLease) Revoked() bool { return l.State == LeaseRevoked }

// PeerAccess contains only data-plane identity, source address and authorization.
type PeerAccess struct {
	PublicKey        string
	TunnelIP         string
	DestinationCIDRs []string
	ExpiresAt        time.Time
}

func (l AccessLease) PeerAccess() PeerAccess {
	return PeerAccess{PublicKey: l.PeerID, TunnelIP: l.TunnelIP, DestinationCIDRs: append([]string(nil), l.DestinationCIDRs...), ExpiresAt: l.ExpiresAt}
}

type TopologyPlacement struct {
	Topology   string
	Worker     string
	Protocol   string
	GatewayID  string
	GatewayURL string
	Generation int
	BoundAt    time.Time
	ObservedAt time.Time
}
