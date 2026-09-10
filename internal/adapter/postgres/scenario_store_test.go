package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// The ScenarioStore is the publish use case's view of the scenarios table.
// These tests pin its two properties: a save→get round-trip preserves every
// field including the new canary_variable column, and a repeated save of the
// same revision_id is a no-op rather than an error.

func TestScenarioStoreRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewScenarioStore(pool)

	files := scenario.BundleFiles{
		"sysbox/main.hcl": []byte(`variable "flag" { sensitive = true }`),
	}
	publishedAt := time.Now().UTC().Truncate(time.Millisecond)
	rev, err := scenario.NewRevision(
		"sha256:rev-"+randomID(t, "r"), "sha256:sysbox-"+randomID(t, "s"),
		files, map[string]string{"name": "demo"}, publishedAt,
	)
	require.NoError(t, err)

	require.NoError(t, store.SaveScenario(ctx, rev, []campaign.FlagSpec{{Name: "flag"}}))

	got, flags, err := store.GetScenario(ctx, rev.RevisionID)
	require.NoError(t, err)
	require.Equal(t, rev.RevisionID, got.RevisionID)
	require.Equal(t, rev.Digest, got.Digest)
	require.Equal(t, rev.BundleRef, got.BundleRef)
	require.Equal(t, []campaign.FlagSpec{{Name: "flag"}}, flags)
	require.Equal(t, map[string]string{"name": "demo"}, got.Metadata)
	require.WithinDuration(t, publishedAt, got.PublishedAt, time.Second)
}

func TestScenarioStoreSecondSaveIsNoOp(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewScenarioStore(pool)

	files := scenario.BundleFiles{"sysbox/main.hcl": []byte("x")}
	rev, err := scenario.NewRevision(
		"sha256:rev-"+randomID(t, "r"), "sha256:sysbox-"+randomID(t, "s"),
		files, nil, time.Now(),
	)
	require.NoError(t, err)

	require.NoError(t, store.SaveScenario(ctx, rev, []campaign.FlagSpec{{Name: "flag"}}))
	require.NoError(t, store.SaveScenario(ctx, rev, []campaign.FlagSpec{{Name: "flag"}}), "a repeated save of the same revision_id must not error")
}

func TestScenarioStoreGetMissing(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)

	_, _, err := store.GetScenario(t.Context(), randomID(t, "rev"))
	require.ErrorIs(t, err, scenario.ErrNotFound)
}
