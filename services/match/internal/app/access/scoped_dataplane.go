package access

import (
	"context"
	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
)

// ScopedDataplane is an optional extension. Source authorization stays in
// WireGuard allowed_ips; destination authorization is a separate server policy.
// Legacy adapters keep the original Dataplane contract and default behavior.
type ScopedDataplane interface {
	RegisterScopedPeer(ctx context.Context, peer coreaccess.PeerAccess) error
}
