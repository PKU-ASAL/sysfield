package core

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAuditMetadataRoundTripsThroughContext(t *testing.T) {
	metadata := AuditMetadata{ActorType: "team", ActorID: "team-a", Action: "connection.rotate", ResourceType: "connection"}
	ctx := WithAuditMetadata(context.Background(), metadata)

	got, ok := AuditMetadataFromContext(ctx)
	require.True(t, ok)
	require.Equal(t, metadata, got)
	_, ok = AuditMetadataFromContext(context.Background())
	require.False(t, ok)
}

func TestConnectionRetryPreservesSandboxAndSelectsRecoveryState(t *testing.T) {
	now := time.Now().UTC()
	for name, current := range map[string]string{"initial connection": "", "failed rotation": "lease-current"} {
		t.Run(name, func(t *testing.T) {
			connection, err := RehydrateConnection(Connection{
				ID: "connection-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a",
				CurrentLeaseID: current, PendingLeaseID: "lease-failed", State: ConnectionFailed,
				ExpiresAt: now.Add(time.Hour), Version: 4, CreatedAt: now, UpdatedAt: now,
			})
			require.NoError(t, err)
			old, err := connection.Retry("lease-replacement", now.Add(2*time.Hour))
			require.NoError(t, err)
			require.Equal(t, "lease-failed", old)
			require.Equal(t, "sandbox-a", connection.SandboxID)
			require.Equal(t, "lease-replacement", connection.PendingLeaseID)
			expected := ConnectionConfiguring
			if current != "" {
				expected = ConnectionRotating
			}
			require.Equal(t, expected, connection.State)
		})
	}
}
