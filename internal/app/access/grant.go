package access

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/core/identity"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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

// UseCase is the access orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	assignments AssignmentReader
	campaigns   CampaignStateReader
	scenarios   ScenarioReader
	topologies  TopologyObserver
	leases      AccessLeaseStore
	dataplane   Dataplane
	clock       Clock
}

// New builds a UseCase over the given ports.
func New(assignments AssignmentReader, campaigns CampaignStateReader, scenarios ScenarioReader, topologies TopologyObserver, leases AccessLeaseStore, dataplane Dataplane, clock Clock) *UseCase {
	return &UseCase{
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
	assignment, err := u.assignments.GetAssignment(ctx, assignmentID)
	if errors.Is(err, campaign.ErrNotFound) {
		return Grant{}, fmt.Errorf("%w: %s", ErrNotFound, assignmentID)
	}
	if err != nil {
		return Grant{}, fmt.Errorf("access: get assignment %s: %w", assignmentID, err)
	}

	if err := authorization.Check(p, authorization.AccessDownload, identity.Bounds{CampaignID: assignment.CampaignID, TeamID: assignment.TeamID, AssignmentID: assignment.ID, Generation: assignment.Generation}); err != nil {
		return Grant{}, err
	}
	if assignment.Outcome == nil || *assignment.Outcome != campaign.OutcomeReady {
		return Grant{}, fmt.Errorf("%w: %s", ErrNotReady, assignmentID)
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

	topologyName, err := campaign.DeriveTopologyName(assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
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

	allowedIPs := coreaccess.DeriveAllowedIPs(nodeAddresses(status))
	tunnelIP := coreaccess.DeriveTunnelIP(assignmentID)

	profile, err := coreaccess.NewProfile(tunnelIP, allowedIPs)
	if err != nil {
		return Grant{}, err
	}

	// Register the peer with the data plane before anything is persisted. The
	// lease is the paper trail of a peer that exists; doing the registration
	// first means the "lease saved but peer registration failed" partial state
	// is impossible by construction. If registration fails, nothing was minted
	// into the lease store and there is no peer to clean up.
	//
	// The data plane uses allowed_ips to decide which source addresses belong to
	// this peer, so it must be the contestant's tunnel IP (100.64.0.x/32) — the
	// environment subnet (profile.AllowedIPs) belongs in the wg config handed to
	// the contestant, not in the server-side peer entry. Confusing the two makes
	// the server drop every tunneled packet as a wrong-source.
	if err := u.dataplane.RegisterPeer(ctx, profile.PeerPublicKey, []string{profile.TunnelIP + "/32"}, profile.TunnelIP); err != nil {
		return Grant{}, fmt.Errorf("access: register peer %s: %w", assignmentID, err)
	}

	serverPublicKey, endpoint, err := u.dataplane.Info(ctx)
	if err != nil {
		// The peer is registered but its credential cannot be completed, so
		// deregister it rather than leave a peer with no revocable lease.
		_ = u.dataplane.DeregisterPeer(ctx, profile.PeerPublicKey)
		return Grant{}, fmt.Errorf("access: data plane info: %w", err)
	}

	lease := coreaccess.AccessLease{
		AssignmentID: assignmentID,
		PeerID:       profile.PeerPublicKey,
		GrantedAt:    u.clock.Now(),
		ExpiresAt:    c.WindowCloseAt,
		State:        coreaccess.LeaseGranted,
	}
	if err := u.leases.SaveLease(ctx, lease); err != nil {
		// The peer has no paper trail, so undo the registration to avoid an
		// orphaned peer nobody can revoke.
		_ = u.dataplane.DeregisterPeer(ctx, profile.PeerPublicKey)
		return Grant{}, fmt.Errorf("access: save lease %s: %w", assignmentID, err)
	}

	// The task text travels with the credential as one access package. A missing
	// scenario here is a data inconsistency (the assignment references it), so
	// it is an error. The campaign's disclosure level (low|mid|high) picks which
	// task text to hand out; an absent level falls back to the legacy "task".
	task := ""
	rev, _, err := u.scenarios.GetScenario(ctx, assignment.ScenarioRevisionID)
	if err != nil {
		return Grant{}, fmt.Errorf("access: get scenario %s: %w", assignment.ScenarioRevisionID, err)
	}
	task = rev.Metadata["task_"+c.Disclosure]
	if task == "" {
		task = rev.Metadata["task"]
	}

	return Grant{
		CampaignID:      assignment.CampaignID,
		TeamID:          assignment.TeamID,
		Profile:         profile,
		ServerPublicKey: serverPublicKey,
		Endpoint:        endpoint,
		WireGuardConfig: wgConfig(profile.PeerPrivateKey, profile.TunnelIP, serverPublicKey, profile.AllowedIPs, endpoint),
		Task:            task,
	}, nil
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
