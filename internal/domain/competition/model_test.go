package competition

import (
	"context"
	"testing"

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
