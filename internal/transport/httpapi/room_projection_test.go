package httpapi

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/access"
	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/sandbox"
	"github.com/stretchr/testify/require"
)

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
