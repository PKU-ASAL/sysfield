package access

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"testing"
	"time"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type fakePlacementReader struct {
	placement TopologyPlacement
	err       error
}

func (f fakePlacementReader) GetPlacement(context.Context, string) (TopologyPlacement, error) {
	return f.placement, f.err
}

type fakePlacementStore struct {
	saved []coreaccess.TopologyPlacement
	err   error
}

func (f *fakePlacementStore) SavePlacement(_ context.Context, p coreaccess.TopologyPlacement) error {
	f.saved = append(f.saved, p)
	return f.err
}

type fakeGatewayResolver struct {
	byWorker map[string]Gateway
	byID     map[string]Gateway
	err      error
}

func (f fakeGatewayResolver) ForWorker(worker string) (Gateway, error) {
	if f.err != nil {
		return Gateway{}, f.err
	}
	g, ok := f.byWorker[worker]
	if !ok {
		return Gateway{}, errors.New("unmapped agent")
	}
	return g, nil
}

func (f fakeGatewayResolver) ForLease(id, _ string) (Gateway, error) {
	if f.err != nil {
		return Gateway{}, f.err
	}
	g, ok := f.byID[id]
	if !ok {
		return Gateway{}, errors.New("unknown gateway")
	}
	return g, nil
}

func TestPlacementRoutingUsesWorkerGatewayAndPersistsIdentity(t *testing.T) {
	assignment := readyAssignment()
	topology, err := campaign.DeriveTopologyName(assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
	require.NoError(t, err)
	dp := readyDataplane()
	leases := &fakeLeases{}
	placements := &fakePlacementStore{}
	boundAt := time.Date(2026, 10, 3, 4, 0, 0, 0, time.UTC)
	gateway := Gateway{ID: "gateway-worker-02", ControlURL: "http://worker-02:39881", Dataplane: dp}
	u := newUseCase(&fakeAssignments{assignment: assignment}, &fakeCampaigns{state: campaign.StateOpen},
		&fakeTopologies{status: readyTopology()}, leases, nil, ClockFunc(time.Now)).
		WithPlacementRouting(fakePlacementReader{placement: TopologyPlacement{
			Topology: topology, Worker: "worker-02", Protocol: "placement.v1", BoundAt: boundAt,
		}}, placements, fakeGatewayResolver{byWorker: map[string]Gateway{"worker-02": gateway}})

	_, err = u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, assignment.ID)
	require.NoError(t, err)
	require.Len(t, placements.saved, 1)
	require.Equal(t, "worker-02", placements.saved[0].Worker)
	require.Equal(t, "gateway-worker-02", placements.saved[0].GatewayID)
	require.Len(t, leases.saved, 1)
	require.Equal(t, topology, leases.saved[0].Topology)
	require.Equal(t, "worker-02", leases.saved[0].Worker)
	require.Equal(t, gateway.ID, leases.saved[0].GatewayID)
	require.Equal(t, gateway.ControlURL, leases.saved[0].GatewayURL)
	require.Equal(t, dp.endpoint, leases.saved[0].GatewayEndpoint)
}

func TestPlacementRoutingFailsClosedWhenPlacementOrGatewayMissing(t *testing.T) {
	assignment := readyAssignment()
	placedTopology, err := campaign.DeriveTopologyName(assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
	require.NoError(t, err)
	store := &fakePlacementStore{}
	for _, reader := range []fakePlacementReader{
		{err: errors.New("404")},
		{placement: TopologyPlacement{Topology: "wrong", Worker: "worker-01", Protocol: "placement.v1", BoundAt: time.Now()}},
		{placement: TopologyPlacement{Topology: placedTopology, Protocol: "placement.v1", BoundAt: time.Now()}},
		{placement: TopologyPlacement{Topology: placedTopology, Worker: "worker-01", BoundAt: time.Now()}},
		{placement: TopologyPlacement{Topology: placedTopology, Worker: "worker-01", Protocol: "placement.v1"}},
	} {
		u := newUseCase(&fakeAssignments{assignment: assignment}, &fakeCampaigns{state: campaign.StateOpen},
			&fakeTopologies{status: readyTopology()}, &fakeLeases{}, nil, ClockFunc(time.Now)).
			WithPlacementRouting(reader, store, fakeGatewayResolver{})
		_, err := u.GrantAccess(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, assignment.ID)
		require.ErrorIs(t, err, ErrPlacementUnavailable)
	}
}

func TestRevokeKeepsLeaseRetryableUntilOriginalGatewaySucceeds(t *testing.T) {
	dp := readyDataplane()
	dp.deregisterErr = errors.New("down")
	resolver := fakeGatewayResolver{byID: map[string]Gateway{
		"gw-02": {ID: "gw-02", ControlURL: "http://worker-02:39881", Dataplane: dp},
	}}
	// The routed revoke requires the durable gateway identity returned by the store.
	routed := &routedLeaseFake{lease: coreaccess.AccessLease{AssignmentID: "assign-1", PeerID: "peer-1", GatewayID: "gw-02", GatewayURL: "http://worker-02:39881"}}
	u := newUseCase(&fakeAssignments{assignment: readyAssignment()}, &fakeCampaigns{}, &fakeTopologies{}, routed, nil, ClockFunc(time.Now))
	u.gateways = resolver
	require.Error(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.False(t, routed.marked)
	dp.deregisterErr = nil
	require.NoError(t, u.RevokeAccess(t.Context(), "assign-1"))
	require.True(t, routed.marked)
}

type routedLeaseFake struct {
	fakeLeases
	lease  coreaccess.AccessLease
	marked bool
}

func (f *routedLeaseFake) SaveLease(context.Context, coreaccess.AccessLease) error { return nil }
func (f *routedLeaseFake) ActiveLeases(context.Context, string) ([]coreaccess.AccessLease, error) {
	if f.marked {
		return nil, nil
	}
	return []coreaccess.AccessLease{f.lease}, nil
}
func (f *routedLeaseFake) MarkLeaseRevoked(context.Context, string, string) error {
	f.marked = true
	return nil
}

func (f *routedLeaseFake) LeaseByPeer(context.Context, string) (coreaccess.AccessLease, error) {
	return f.lease, nil
}
func (f *routedLeaseFake) RevokeLease(context.Context, string) ([]string, error) {
	if f.marked {
		return nil, nil
	}
	return []string{f.lease.PeerID}, nil
}
func (f *routedLeaseFake) MarkDeregistered(context.Context, []string) error {
	f.marked = true
	return nil
}
