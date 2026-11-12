package access

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"sync"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

// Grant is the complete credential a successful grant produces: the peer's
// structured Profile, the data plane's identity, and the full wg-quick config
// assembled from the two. ServerPublicKey and Endpoint are what /v1/info
// reports; WireGuardConfig is the string a team pastes into its own client.
type Grant struct {
	// CampaignID and TeamID identify the grant's owner. The HTTP layer uses
	// them to sign the contestant token that travels with the credential.
	CampaignID string
	TeamID     string

	Profile         coreaccess.Profile
	ServerPublicKey string
	Endpoint        string
	WireGuardConfig string
	// Task is the scenario's task text (the competition-side "题面"), handed to
	// the team together with the credential so the two live in one access
	// package. Empty when the scenario's metadata.yaml declared no task.
	Task string
}

// UseCase serializes grant/revoke mutations within the single control plane.
// Lease ownership and allocation remain persistent database state.
type UseCase struct {
	recovery       sync.Mutex
	recoveryCursor string
	// sweepMu plus the two cursors keep a bounded background sweep making
	// progress: a round that runs out of budget on its first items resumes past
	// them instead of spending every round on the same head.
	sweepMu        sync.Mutex
	revokeCursor   string
	expiryCursor   string
	coordinator    coordination.Coordinator
	assignments    AssignmentReader
	campaigns      CampaignStateReader
	scenarios      ScenarioReader
	topologies     TopologyObserver
	leases         AccessLeaseStore
	dataplane      Dataplane
	placements     PlacementReader
	placementStore PlacementStore
	gateways       GatewayResolver
	clock          Clock
}

// New builds a UseCase over the given ports.
func New(assignments AssignmentReader, campaigns CampaignStateReader, scenarios ScenarioReader, topologies TopologyObserver, leases AccessLeaseStore, dataplane Dataplane, clock Clock) *UseCase {
	return &UseCase{coordinator: coordination.NewKeyed(),
		assignments: assignments,
		campaigns:   campaigns,
		scenarios:   scenarios,
		topologies:  topologies,
		leases:      leases,
		dataplane:   dataplane,
		clock:       clock,
	}
}

// GrantAccess grants a team access to its environment. The order of the gates
// is the order the spec demands (docs/design/agent-native-and-access.md 3.3):
// the assignment must have converged to a ready outcome, the campaign window
// must be open, and the topology's nodes must still be observable so the
// credential's allowed IPs reflect a real environment network. Only then is a
// keypair minted, the peer registered with the data plane, the data plane's own
// identity fetched, and the lease saved; the returned Grant carries the full
// WireGuard config to hand the team.
func (u *UseCase) GrantAccess(ctx context.Context, p identity.Principal, assignmentID string) (Grant, error) {
	if p.SubjectID == "" {
		return Grant{}, identity.ErrUnauthenticated
	}
	var out Grant
	err := u.coordinator.Run(ctx, assignmentID, func(runCtx context.Context) error {
		var err error
		out, err = u.GrantAccessWithinScope(runCtx, p, assignmentID)
		return err
	})
	return out, err
}

func (u *UseCase) grantAccess(ctx context.Context, p identity.Principal, assignmentID string) (Grant, error) {
	if p.SubjectID == "" {
		return Grant{}, identity.ErrUnauthenticated
	}
	assignment, err := u.assignments.GetAssignment(ctx, assignmentID)
	if errors.Is(err, campaign.ErrNotFound) {
		return Grant{}, fmt.Errorf("%w: %s", ErrNotFound, assignmentID)
	}
	if err != nil {
		return Grant{}, fmt.Errorf("access: get assignment %s: %w", assignmentID, err)
	}

	if err := authorization.Check(p, authorization.AccessDownload, identity.Bounds{CampaignID: assignment.CampaignID, TeamID: assignment.RedTeamID, AssignmentID: assignment.ID, Generation: assignment.Generation}); err != nil {
		return Grant{}, err
	}
	if !assignment.ReadyForAccess() {
		return Grant{}, fmt.Errorf("%w: %s", ErrNotReady, assignmentID)
	}

	rev, _, err := u.scenarios.GetScenario(ctx, assignment.ScenarioRevisionID)
	if err != nil {
		return Grant{}, fmt.Errorf("access: get scenario: %w", err)
	}
	policy, err := scenario.ParseVisibility(rev.Metadata)
	if err != nil {
		// A malformed visibility policy must fail closed, never widen to /24.
		return Grant{}, fmt.Errorf("access: visibility policy: %w", err)
	}

	c, err := u.campaigns.GetCampaignState(ctx, assignment.CampaignID)
	if errors.Is(err, campaign.ErrNotFound) {
		return Grant{}, fmt.Errorf("%w: %s", ErrNotFound, assignment.CampaignID)
	}
	if err != nil {
		return Grant{}, fmt.Errorf("access: get campaign %s state: %w", assignment.CampaignID, err)
	}
	if c.State != campaign.StateOpen {
		return Grant{}, fmt.Errorf("%w: %s", ErrWindowClosed, assignment.CampaignID)
	}
	// The state machine says "open", but the window times are the real gate:
	// a campaign opened before window_open_at or past window_close_at must not
	// hand out credentials.
	if now := u.clock.Now(); now.Before(c.WindowOpenAt) || !now.Before(c.WindowCloseAt) {
		return Grant{}, fmt.Errorf("%w: %s", ErrWindowClosed, assignment.CampaignID)
	}

	topologyName, err := assignment.TopologyForGeneration(assignment.Generation)
	if err != nil {
		return Grant{}, fmt.Errorf("access: derive topology name: %w", err)
	}

	status, err := u.topologies.Observe(ctx, topologyName)
	if err != nil {
		return Grant{}, fmt.Errorf("access: observe topology %s: %w", topologyName, err)
	}
	if status == nil {
		// The assignment claims a ready outcome, which means its topology
		// existed; a vanished topology now is an inconsistency, not a green
		// light to mint a credential for an unreachable environment.
		return Grant{}, fmt.Errorf("%w: topology %s not observed", ErrNotReady, topologyName)
	}

	var allowedIPs []string
	if policy.EntryOnly {
		// entry-only: exactly the declared entry nodes as /32s — never the
		// whole /24 the legacy derivation would hand out.
		refs := make([]scenario.NodeRef, 0, len(status.Nodes))
		for _, n := range status.Nodes {
			refs = append(refs, scenario.NodeRef{Name: n.Name, Address: n.Address})
		}
		allowedIPs = policy.EntryOnlyAddresses(refs)
	} else {
		allowedIPs = coreaccess.DeriveAllowedIPs(nodeAddresses(status))
	}
	if len(allowedIPs) == 0 {
		return Grant{}, ErrNotReady
	}
	task := rev.Metadata["task_"+c.Disclosure]
	if task == "" {
		task = rev.Metadata["task"]
	}
	gateway, placement, err := u.grantGateway(ctx, topologyName, assignment.Generation)
	if err != nil {
		return Grant{}, err
	}
	dataplane := gateway.Dataplane
	serverPublicKey, endpoint, err := dataplane.Info(ctx)
	if err != nil {
		return Grant{}, fmt.Errorf("access: data plane info: %w", err)
	}
	profile, err := coreaccess.NewProfile("", allowedIPs)
	if err != nil {
		return Grant{}, err
	}
	// Persist the address before touching the data plane, so every possible peer is revocable.
	lease, err := u.leases.ReserveLease(ctx, coreaccess.AccessLease{
		AssignmentID: assignmentID, PeerID: profile.PeerPublicKey, Generation: assignment.Generation,
		Topology: topologyName, AgentID: placement.AgentID, GatewayID: gateway.ID, GatewayURL: gateway.ControlURL, GatewayEndpoint: endpoint,
		DestinationCIDRs: allowedIPs, GrantedAt: u.clock.Now(), ExpiresAt: c.WindowCloseAt, State: coreaccess.LeaseGranted,
	})
	if err != nil {
		return Grant{}, fmt.Errorf("access: reserve lease: %w", err)
	}
	profile.TunnelIP = lease.TunnelIP
	register := func() error { return dataplane.RegisterPeer(ctx, lease.PeerAccess()) }
	if scoped, ok := dataplane.(ScopedDataplane); ok {
		register = func() error { return scoped.RegisterScopedPeer(ctx, lease.PeerAccess()) }
	}
	if err = register(); err != nil {
		// A timeout can mean registration succeeded. Do not release its address until deletion is confirmed.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		cleanupErr := u.leases.RevokePeer(cleanupCtx, lease.PeerID)
		if cleanupErr == nil {
			cleanupErr = u.deregisterPeer(cleanupCtx, lease.PeerID)
			if cleanupErr == nil {
				cleanupErr = u.leases.MarkDeregistered(cleanupCtx, []string{lease.PeerID})
			}
		}
		return Grant{}, errors.Join(fmt.Errorf("access: register peer: %w", err), cleanupErr)
	}

	return Grant{
		CampaignID:      assignment.CampaignID,
		TeamID:          assignment.RedTeamID,
		Profile:         profile,
		ServerPublicKey: serverPublicKey,
		Endpoint:        endpoint,
		WireGuardConfig: wgConfig(profile.PeerPrivateKey, profile.TunnelIP, serverPublicKey, profile.AllowedIPs, endpoint),
		Task:            task,
	}, nil
}

// CoordinateWith installs shared assignment ownership for every access mutation.
func (u *UseCase) CoordinateWith(c coordination.Coordinator) *UseCase {
	u.coordinator = c
	return u
}

// nodeAddresses extracts the topology's node addresses for allowed-IP
// derivation. An empty slice is honest — DeriveAllowedIPs then returns no
// allowed IPs rather than inventing a network.
func nodeAddresses(status *campaign.TopologyStatus) []string {
	addresses := make([]string, 0, len(status.Nodes))
	for _, node := range status.Nodes {
		addresses = append(addresses, node.Address)
	}
	return addresses
}

// GrantAccessWithinScope is the explicit inner operation for provisioning.
// The caller owns lifecycle coordination; this method never reacquires it.
func (u *UseCase) GrantAccessWithinScope(ctx context.Context, p identity.Principal, assignmentID string) (Grant, error) {
	return u.grantAccess(ctx, p, assignmentID)
}
