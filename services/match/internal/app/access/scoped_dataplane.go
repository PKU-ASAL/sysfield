package access

import (
	"context"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

// ScopedDataplane is an optional extension. Source authorization stays in
// WireGuard allowed_ips; destination authorization is a separate server policy.
// Legacy adapters keep the original Dataplane contract and default behavior.
type ScopedDataplane interface {
	RegisterScopedPeer(ctx context.Context, peer coreaccess.PeerAccess) error
}
