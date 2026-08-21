package httpapi

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRoomSnapshotEventIsStableAndSSESafe(t *testing.T) {
	room := RoomSnapshot{SchemaVersion: "1", RoomID: "room-a", AssignmentID: "room-a", Topology: RoomTopology{Nodes: []RoomNode{}, Links: []RoomLink{}}, Events: []RoomEvent{}, Capabilities: map[string]bool{}}
	first, err := newRoomSnapshotEvent(room)
	require.NoError(t, err)
	second, err := newRoomSnapshotEvent(room)
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.NotContains(t, first.ID, "\n")
	require.False(t, strings.Contains(string(first.Data), "provider_handle"))
}
