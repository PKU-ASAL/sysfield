package access

import (
	"context"
	"errors"
	"fmt"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// UseCase is the access orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	assignments AssignmentReader
	campaigns   CampaignStateReader
	topologies  TopologyObserver
	leases      AccessLeaseStore
	clock       Clock
}

// New builds a UseCase over the given ports.
func New(assignments AssignmentReader, campaigns CampaignStateReader, topologies TopologyObserver, leases AccessLeaseStore, clock Clock) *UseCase {
	return &UseCase{
		assignments: assignments,
		campaigns:   campaigns,
		topologies:  topologies,
		leases:      leases,
		clock:       clock,
	}
}

// GrantAccess grants a team access to its environment. The order of the gates
// is the order the spec demands (docs/design/agent-native-and-access.md 3.3):
// the assignment must have converged to a ready outcome, the campaign window
// must be open, and the topology's nodes must still be observable so the
// credential's allowed IPs reflect a real environment network. Only then is a
// keypair minted and the lease saved; the returned Profile is the structured
// credential to hand the team.
func (u *UseCase) GrantAccess(ctx context.Context, assignmentID string) (coreaccess.Profile, error) {
	assignment, err := u.assignments.GetAssignment(ctx, assignmentID)
	if errors.Is(err, campaign.ErrNotFound) {
		return coreaccess.Profile{}, fmt.Errorf("%w: %s", ErrNotFound, assignmentID)
	}
	if err != nil {
		return coreaccess.Profile{}, fmt.Errorf("access: get assignment %s: %w", assignmentID, err)
	}

	if assignment.Outcome == nil || *assignment.Outcome != campaign.OutcomeReady {
		return coreaccess.Profile{}, fmt.Errorf("%w: %s", ErrNotReady, assignmentID)
	}

	state, err := u.campaigns.GetCampaignState(ctx, assignment.CampaignID)
	if errors.Is(err, campaign.ErrNotFound) {
		return coreaccess.Profile{}, fmt.Errorf("%w: %s", ErrNotFound, assignment.CampaignID)
	}
	if err != nil {
		return coreaccess.Profile{}, fmt.Errorf("access: get campaign %s state: %w", assignment.CampaignID, err)
	}
	if state != campaign.StateOpen {
		return coreaccess.Profile{}, fmt.Errorf("%w: %s", ErrWindowClosed, assignment.CampaignID)
	}

	topologyName, err := campaign.DeriveTopologyName(assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
	if err != nil {
		return coreaccess.Profile{}, fmt.Errorf("access: derive topology name: %w", err)
	}

	status, err := u.topologies.Observe(ctx, topologyName)
	if err != nil {
		return coreaccess.Profile{}, fmt.Errorf("access: observe topology %s: %w", topologyName, err)
	}
	if status == nil {
		// The assignment claims a ready outcome, which means its topology
		// existed; a vanished topology now is an inconsistency, not a green
		// light to mint a credential for an unreachable environment.
		return coreaccess.Profile{}, fmt.Errorf("%w: topology %s not observed", ErrNotReady, topologyName)
	}

	allowedIPs := coreaccess.DeriveAllowedIPs(nodeAddresses(status))
	tunnelIP := coreaccess.DeriveTunnelIP(assignmentID)

	profile, err := coreaccess.NewProfile(tunnelIP, allowedIPs)
	if err != nil {
		return coreaccess.Profile{}, err
	}

	lease := coreaccess.AccessLease{
		AssignmentID: assignmentID,
		PeerID:       profile.PeerPublicKey,
		GrantedAt:    u.clock.Now(),
		State:        coreaccess.LeaseGranted,
	}
	if err := u.leases.SaveLease(ctx, lease); err != nil {
		return coreaccess.Profile{}, fmt.Errorf("access: save lease %s: %w", assignmentID, err)
	}

	return profile, nil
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
