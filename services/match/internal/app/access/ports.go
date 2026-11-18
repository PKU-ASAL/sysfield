// Package access is the app-layer use case for C3a
// (docs/design/agent-native-and-access.md): the "参赛者接入" step that grants
// a team access to its ready environment and revokes it again. It knows what
// to do — check readiness, check the campaign window, derive the environment
// network, mint a keypair, and record the lease — and declares the ports it
// needs; it never knows how a store, an observer, or a clock actually work.
// Those live behind adapters, and the WireGuard data plane is one such adapter
// (swappable, not part of this use case).
package access

import (
	"context"
	"errors"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

// ErrNotFound reports that an assignment id resolves to no assignment. The
// HTTP adapter maps it to 404.
var ErrNotFound = errors.New("access: assignment not found")

// ErrNotReady reports that the assignment's environment has not converged yet
// (its outcome is not ready). The HTTP adapter maps it to 409 — the access is
// refused until the environment exists.
var ErrNotReady = errors.New("环境尚未就绪，暂时无法下载")

// ErrWindowClosed reports that the campaign's access window is not open. The
// HTTP adapter maps it to 409 — no credentials may be handed out outside the
// competition window.
var ErrAddressExhausted = errors.New("接入地址已分配完，暂时无法建立连接")

var ErrWindowClosed = errors.New("比赛不在接入时间内，无法下载接入包")

// Clock tells the use case the current time, so the granted timestamp is
// controllable in tests exactly the way publish.Clock is.
type Clock interface {
	Now() time.Time
}

// ClockFunc adapts a plain function to Clock. time.Now itself satisfies this
// directly: ClockFunc(time.Now).
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

// AssignmentReader fetches one assignment by id. The returned campaign.Assignment
// carries everything the use case needs to decide and observe: the campaign id,
// the team/scenario/generation triple used to derive the topology name, and the
// terminal outcome whose "ready" value is the readiness gate.
type AssignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (campaign.Assignment, error)
}

// CampaignStateReader fetches one campaign's state and access window. The use
// case needs both — the state (open?) and the window (now within
// [open_at, close_at)) — to decide whether to hand out credentials.
type CampaignStateReader interface {
	GetCampaignState(ctx context.Context, campaignID string) (campaign.Campaign, error)
}

// ScenarioReader fetches one scenario revision, from which the use case reads
// the task text to hand the team as part of the access credential. The second
// return (the flag list) is unused here, but sharing the store's existing
// GetScenario signature keeps one query path instead of two.
type ScenarioReader interface {
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

// TopologyObserver reads one topology's current status, the same Observe half
// the reconciler and HTTP read path use. Its Nodes carry the environment's
// node addresses, from which the allowed IPs are derived.
type TopologyObserver interface {
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)
}

// AccessLeaseStore reserves a unique address before registration and retains it
// until deregistration is confirmed. RevokeLease returns all pending peers,
// including already-revoked ones, so an interrupted revoke remains retryable.
type AccessLeaseStore interface {
	RecoveryCandidates(ctx context.Context, now time.Time) ([]string, error)
	RecoverableLease(ctx context.Context, peerID string, now time.Time) (coreaccess.AccessLease, bool, error)
	ReserveLease(ctx context.Context, lease coreaccess.AccessLease) (coreaccess.AccessLease, error)
	RevokePeer(ctx context.Context, peerID string) error
	RevokeLease(ctx context.Context, assignmentID string) ([]string, error)
	MarkDeregistered(ctx context.Context, peerIDs []string) error
	PendingDeregistration(ctx context.Context) ([]coreaccess.AccessLease, error)
	ExpiredAssignments(ctx context.Context, now time.Time) ([]string, error)
}

// Dataplane is the swappable WireGuard data plane the use case drives. It is a
// consumer-owned port: the use case declares the three questions it needs
// answered ("what is your key and endpoint", "register this peer", "remove
// this peer"), and internal/adapter/wireguard implements them over HTTP. The
// use case never knows how the bytes move.
type Dataplane interface {
	Info(ctx context.Context) (serverPublicKey, endpoint string, err error)
	RegisterPeer(ctx context.Context, peer coreaccess.PeerAccess) error
	DeregisterPeer(ctx context.Context, peerPublicKey string) error
}

// TopologyPlacement says which worker holds a topology and since when. The
// reader has already checked that it understands the record; Protocol names
// the contract it was read under and is stored with the placement.
type TopologyPlacement struct {
	Topology string
	Worker   string
	Protocol string
	BoundAt  time.Time
}

type PlacementReader interface {
	GetPlacement(ctx context.Context, topologyName string) (TopologyPlacement, error)
}

type PlacementStore interface {
	SavePlacement(ctx context.Context, placement coreaccess.TopologyPlacement) error
}

type Gateway struct {
	ID         string
	ControlURL string
	Dataplane  Dataplane
}

// GatewayResolver binds a worker to its configured gateway and reconstructs the
// original gateway client for durable revocation retries.
type GatewayResolver interface {
	ForWorker(worker string) (Gateway, error)
	ForLease(gatewayID, controlURL string) (Gateway, error)
}
