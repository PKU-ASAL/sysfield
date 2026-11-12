package access

import (
	"context"
	"errors"
	"fmt"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

var ErrPlacementUnavailable = errors.New("access: placement unavailable")

// GatewayLeaseReader returns the immutable routing receipt for every peer,
// including revoked peers whose deregistration has not yet been confirmed.
type GatewayLeaseReader interface {
	LeaseByPeer(context.Context, string) (coreaccess.AccessLease, error)
}

func (u *UseCase) WithPlacementRouting(reader PlacementReader, store PlacementStore, gateways GatewayResolver) *UseCase {
	u.placements, u.placementStore, u.gateways = reader, store, gateways
	return u
}

func (u *UseCase) grantGateway(ctx context.Context, topology string, generation int) (Gateway, TopologyPlacement, error) {
	if u.gateways == nil {
		return Gateway{Dataplane: u.dataplane}, TopologyPlacement{}, nil
	}
	if u.placements == nil || u.placementStore == nil {
		return Gateway{}, TopologyPlacement{}, ErrPlacementUnavailable
	}
	placement, err := u.placements.GetPlacement(ctx, topology)
	if err != nil || placement.SchemaVersion != 1 || placement.Topology != topology || placement.AgentID == "" || placement.Protocol != "agent.v1" || placement.BoundAt.IsZero() {
		return Gateway{}, placement, fmt.Errorf("%w: invalid placement for %s: %v", ErrPlacementUnavailable, topology, err)
	}
	gateway, err := u.gateways.ForAgent(placement.AgentID)
	if err != nil || gateway.ID == "" || gateway.ControlURL == "" || gateway.Dataplane == nil {
		return Gateway{}, placement, fmt.Errorf("%w: gateway for %s: %v", ErrPlacementUnavailable, placement.AgentID, err)
	}
	err = u.placementStore.SavePlacement(ctx, coreaccess.TopologyPlacement{
		Topology: topology, AgentID: placement.AgentID, Protocol: placement.Protocol,
		GatewayID: gateway.ID, GatewayURL: gateway.ControlURL, Generation: generation,
		BoundAt: placement.BoundAt, ObservedAt: u.clock.Now(),
	})
	if err != nil {
		return Gateway{}, placement, fmt.Errorf("%w: persist placement: %v", ErrPlacementUnavailable, err)
	}
	return gateway, placement, nil
}

func (u *UseCase) dataplaneForLease(ctx context.Context, lease coreaccess.AccessLease) (Dataplane, error) {
	if u.gateways == nil {
		return u.dataplane, nil
	}
	if lease.GatewayID == "" || lease.GatewayURL == "" {
		reader, ok := u.leases.(GatewayLeaseReader)
		if !ok {
			return nil, fmt.Errorf("%w: peer has no persisted gateway", ErrPlacementUnavailable)
		}
		var err error
		lease, err = reader.LeaseByPeer(ctx, lease.PeerID)
		if err != nil {
			return nil, fmt.Errorf("%w: read peer gateway: %v", ErrPlacementUnavailable, err)
		}
	}
	gateway, err := u.gateways.ForLease(lease.GatewayID, lease.GatewayURL)
	if err != nil || gateway.Dataplane == nil {
		return nil, fmt.Errorf("%w: original gateway: %v", ErrPlacementUnavailable, err)
	}
	return gateway.Dataplane, nil
}

func (u *UseCase) deregisterPeer(ctx context.Context, peerID string) error {
	dataplane, err := u.dataplaneForLease(ctx, coreaccess.AccessLease{PeerID: peerID})
	if err != nil {
		return err
	}
	return dataplane.DeregisterPeer(ctx, peerID)
}
