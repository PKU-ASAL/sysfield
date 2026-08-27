package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type topologyMetadataQueryFake struct {
	metadata scenario.TopologyMetadata
	err      error
	seen     string
}

func (q *topologyMetadataQueryFake) GetRevisionTopologyMetadata(_ context.Context, revisionID string) (scenario.TopologyMetadata, error) {
	q.seen = revisionID
	return q.metadata, q.err
}

type sandboxQueryFake struct {
	box sandbox.Sandbox
	err error
}

type competitionStateFake struct {
	competition competition.Competition
}

func (q competitionStateFake) GetCompetitionForAssignment(context.Context, string) (competition.Competition, error) {
	return q.competition, nil
}

type observationQueryFake struct {
	items []observation.Source
}

func (q observationQueryFake) UpsertObservationSource(context.Context, observation.Source) error {
	return nil
}

func (q observationQueryFake) GetObservationSource(context.Context, string) (observation.Source, error) {
	return observation.Source{}, sandbox.ErrNotFound
}

func (q observationQueryFake) ListObservationSources(_ context.Context, competitionID string) ([]observation.Source, error) {
	out := make([]observation.Source, 0, len(q.items))
	for _, item := range q.items {
		if item.CompetitionID == competitionID {
			out = append(out, item)
		}
	}
	return out, nil
}

func (q sandboxQueryFake) GetSandbox(context.Context, string) (sandbox.Sandbox, error) {
	return q.box, q.err
}

func (q sandboxQueryFake) ListSandboxes(context.Context) ([]sandbox.Sandbox, error) {
	return []sandbox.Sandbox{q.box}, nil
}

func TestBuildRoomSnapshotTeamProjectionIsBounded(t *testing.T) {
	now := time.Now().UTC()
	handle, err := sandbox.NewProviderHandle([]byte(`{"resource":"sb-a"}`))
	require.NoError(t, err)
	box, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: "sb-a", RevisionID: "rev-easy", Provider: "sysbox", Generation: 2,
		State: sandbox.SandboxReady, Version: 4, ProviderHandle: handle,
		ProviderInstanceKey: "sb-a", ProviderOperation: sandbox.ProviderOperation{ExternalID: "op-a", InstanceKey: "sb-a", Status: sandbox.OperationSucceeded, Handle: handle}, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	conn := access.Connection{ID: "conn-a", AssignmentID: "assign-a", SandboxID: "sb-a", State: access.ConnectionActive, CurrentLeaseID: "lease-a", Version: 2, ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now}
	assignment := competition.Assignment{ID: "assign-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sb-a", CreatedAt: now}

	room := buildRoomSnapshot(assignment, box, &conn, roomRoleTeam)
	require.Equal(t, "1", room.SchemaVersion)
	require.Equal(t, "assign-a", room.RoomID)
	require.Equal(t, "challenge-a", room.ChallengeID)
	require.Equal(t, "rev-easy", room.Revision)
	require.Len(t, room.Topology.Nodes, 1)
	require.Equal(t, "ready", room.Topology.Nodes[0].State)
	require.Empty(t, room.ObservationRefs)
	require.NotContains(t, room.Capabilities, "admin_observations")
	require.True(t, room.Capabilities["profile"])
	require.NotEmpty(t, room.Events)
}

func TestBuildRoomSnapshotAdminIncludesSafeObservationReferences(t *testing.T) {
	now := time.Now().UTC()
	box, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: "sb-b", RevisionID: "rev-medium", Provider: "firecracker", Generation: 1,
		State: sandbox.SandboxQuarantined, QuarantineReason: "health probe failed", Version: 3, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	assignment := competition.Assignment{ID: "assign-b", TeamID: "team-b", ChallengeID: "challenge-b", SandboxID: "sb-b", CreatedAt: now}

	room := buildRoomSnapshot(assignment, box, nil, roomRoleAdmin)
	require.Len(t, room.ObservationRefs, 1)
	require.Equal(t, "sandbox", room.ObservationRefs[0].Kind)
	require.Equal(t, "health probe failed", room.ObservationRefs[0].Summary)
	require.True(t, room.Capabilities["admin_observations"])
}

func TestBuildRoomSnapshotUsesTopologyMetadataWhenAvailable(t *testing.T) {
	now := time.Now().UTC()
	handle, err := sandbox.NewProviderHandle([]byte(`{"resource":"sb-campus"}`))
	require.NoError(t, err)
	box, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: "sb-campus", RevisionID: "rev-campaign-L3-easy", Provider: "sysbox", Generation: 3,
		State: sandbox.SandboxReady, Version: 5, ProviderHandle: handle,
		ProviderInstanceKey: "sb-campus", ProviderOperation: sandbox.ProviderOperation{ExternalID: "op-campus", InstanceKey: "sb-campus", Status: sandbox.OperationSucceeded, Handle: handle},
		CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	assignment := competition.Assignment{ID: "assign-campus", TeamID: "team-a", ChallengeID: "campaign-L3-easy", SandboxID: "sb-campus", CreatedAt: now}
	metadata := scenario.TopologyMetadata{
		Version: 1,
		Nodes: []scenario.TopologyMetadataNode{
			{ID: "edge", Label: "Edge Gateway", Kind: "gateway", Zone: "ingress"},
			{ID: "portal", Label: "Legacy Portal", Kind: "web", Zone: "dmz"},
		},
		Links: []scenario.TopologyMetadataLink{{ID: "edge-portal", Source: "edge", Target: "portal"}},
	}

	room := buildRoomSnapshotWithTopology(assignment, box, nil, roomRoleTeam, &metadata)
	require.Len(t, room.Topology.Nodes, 2)
	require.Equal(t, "edge", room.Topology.Nodes[0].ID)
	require.Equal(t, "Edge Gateway", room.Topology.Nodes[0].Label)
	require.Equal(t, "ready", room.Topology.Nodes[0].State)
	require.Equal(t, int64(3), room.Topology.Nodes[0].Generation)
	require.Len(t, room.Topology.Links, 1)
	require.Equal(t, "edge-portal", room.Topology.Links[0].ID)
	require.Equal(t, "active", room.Topology.Links[0].State)
	require.Equal(t, "sandbox.state", room.Events[0].Type)
}

func TestLoadRoomSnapshotReadsTopologyMetadataByRevision(t *testing.T) {
	now := time.Now().UTC()
	handle, err := sandbox.NewProviderHandle([]byte(`{"resource":"sb-campus"}`))
	require.NoError(t, err)
	box, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: "sb-campus", RevisionID: "rev-campaign-L3-easy", Provider: "sysbox", Generation: 3,
		State: sandbox.SandboxReady, Version: 5, ProviderHandle: handle,
		ProviderInstanceKey: "sb-campus", ProviderOperation: sandbox.ProviderOperation{ExternalID: "op-campus", InstanceKey: "sb-campus", Status: sandbox.OperationSucceeded, Handle: handle},
		CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	assignment := competition.Assignment{ID: "assign-campus", TeamID: "team-a", ChallengeID: "campaign-L3-easy", SandboxID: "sb-campus", CreatedAt: now}
	query := &topologyMetadataQueryFake{metadata: scenario.TopologyMetadata{Version: 1, Nodes: []scenario.TopologyMetadataNode{{ID: "edge", Label: "Edge Gateway", Kind: "gateway", Zone: "ingress"}}, Links: []scenario.TopologyMetadataLink{}}}
	s := &server{
		sandboxes: sandboxQueryFake{box: box},
		topology:  query,
	}

	room, err := s.loadRoomSnapshot(contextRequestFake{ctx: context.Background()}, assignment, roomRoleTeam)
	require.NoError(t, err)
	require.Equal(t, "rev-campaign-L3-easy", query.seen)
	require.Len(t, room.Topology.Nodes, 1)
	require.Equal(t, "edge", room.Topology.Nodes[0].ID)
}

func TestLoadRoomSnapshotIncludesBoundedObservationReferences(t *testing.T) {
	now := time.Now().UTC()
	handle, err := sandbox.NewProviderHandle([]byte(`{"resource":"sb-campus"}`))
	require.NoError(t, err)
	box, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{
		ID: "sb-campus", RevisionID: "rev-campaign-L3-easy", Provider: "sysbox", Generation: 3,
		State: sandbox.SandboxReady, Version: 5, ProviderHandle: handle,
		ProviderInstanceKey: "sb-campus", ProviderOperation: sandbox.ProviderOperation{ExternalID: "op-campus", InstanceKey: "sb-campus", Status: sandbox.OperationSucceeded, Handle: handle},
		CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	assignment := competition.Assignment{ID: "assign-campus", TeamID: "team-a", ChallengeID: "campaign-L3-easy", SandboxID: "sb-campus", CreatedAt: now}
	c := competition.Competition{ID: "competition-a", Name: "Competition A", State: competition.CompetitionRunning, Version: 1, CreatedAt: now, UpdatedAt: now}
	s := &server{
		sandboxes:        sandboxQueryFake{box: box},
		competitionState: competitionStateFake{competition: c},
		observations: observationQueryFake{items: []observation.Source{{
			ID: "observation:assign-campus:tetragon-host", CompetitionID: "competition-a", AssignmentID: "assign-campus", SandboxID: "sb-campus",
			Generation: 3, Type: observation.SourceTetragon, Status: observation.StatusReady, CorrelationID: "corr", ExternalRef: "tetragon://raw", UpdatedAt: now,
		}}},
	}

	room, err := s.loadRoomSnapshot(contextRequestFake{ctx: context.Background()}, assignment, roomRoleTeam)
	require.NoError(t, err)
	require.Len(t, room.ObservationRefs, 1)
	require.Equal(t, "tetragon", room.ObservationRefs[0].Kind)
	require.Equal(t, "ready", room.ObservationRefs[0].State)
	require.NotContains(t, room.ObservationRefs[0].Summary, "tetragon://raw")
}

type contextRequestFake struct{ ctx context.Context }

func (r contextRequestFake) Context() context.Context { return r.ctx }
