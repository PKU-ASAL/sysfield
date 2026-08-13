package postgres

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	store, err := Open(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	require.NoError(t, store.ResetForTest(context.Background()))
	return store
}

func TestRevisionRoundTrip(t *testing.T) {
	store := testStore(t)
	revision, err := core.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))

	got, err := store.GetRevision(context.Background(), revision.ID)
	require.NoError(t, err)
	require.Equal(t, revision.ID, got.ID)
	require.WithinDuration(t, revision.CreatedAt, got.CreatedAt, time.Microsecond)
	require.Equal(t, time.UTC, got.CreatedAt.Location())
	require.Equal(t, revision.Content(), got.Content())

	byDigest, err := store.FindRevisionByDigest(context.Background(), revision.ScenarioID, revision.Digest)
	require.NoError(t, err)
	require.Equal(t, revision.ID, byDigest.ID)
}

func TestCreateSandboxesIsAtomicAndListsByID(t *testing.T) {
	store := testStore(t)
	revision, err := core.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	a, err := core.NewSandbox("box-b", revision.ID, "sysbox")
	require.NoError(t, err)
	b, err := core.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)

	require.NoError(t, store.CreateSandboxes(context.Background(), []core.Sandbox{a, b}))
	got, err := store.ListSandboxes(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"box-a", "box-b"}, []string{got[0].ID(), got[1].ID()})

	c, err := core.NewSandbox("box-c", revision.ID, "sysbox")
	require.NoError(t, err)
	require.ErrorIs(t, store.CreateSandboxes(context.Background(), []core.Sandbox{c, a}), core.ErrAlreadyExists)
	_, err = store.GetSandbox(context.Background(), c.ID())
	require.ErrorIs(t, err, core.ErrNotFound)
}

func TestUpdateSandboxUsesOptimisticVersion(t *testing.T) {
	store := testStore(t)
	revision, err := core.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := core.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []core.Sandbox{box}))
	stale := box
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, store.UpdateSandbox(context.Background(), box, 0))
	require.ErrorIs(t, store.UpdateSandbox(context.Background(), stale, 0), core.ErrConflict)
}

func TestUpdateSandboxRejectsNonSequentialVersion(t *testing.T) {
	store := testStore(t)
	revision, err := core.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := core.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []core.Sandbox{box}))
	require.ErrorIs(t, store.UpdateSandbox(context.Background(), box, 0), core.ErrConflict)
}

func TestSandboxRoundTripPreservesOpaqueProviderJSONDefensively(t *testing.T) {
	store := testStore(t)
	revision, err := core.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := core.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	raw := json.RawMessage(`{"workspace":{"id":"opaque-1"},"run":"run-1"}`)
	handle, err := core.NewProviderHandle(raw)
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(core.ProviderOperation{ExternalID: "run-1", Status: core.OperationRunning, Handle: handle}))
	require.NoError(t, store.CreateSandboxes(context.Background(), []core.Sandbox{box}))
	raw[0] = 'X'

	got, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.JSONEq(t, `{"workspace":{"id":"opaque-1"},"run":"run-1"}`, string(got.ProviderHandle().RawMessage()))
	returned := got.ProviderHandle().RawMessage()
	returned[0] = 'X'
	require.True(t, got.ProviderHandle().Valid())
}
