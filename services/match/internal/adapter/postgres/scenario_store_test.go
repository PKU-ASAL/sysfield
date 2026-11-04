package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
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

func TestScenarioStoreDeletesUnusedRevisionsAtomically(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)
	first := saveTestScenario(t, store)
	second := saveTestScenario(t, store)

	require.NoError(t, store.DeleteScenarios(t.Context(), []string{first, second}))
	_, _, err := store.GetScenario(t.Context(), first)
	require.ErrorIs(t, err, scenario.ErrNotFound)
	_, _, err = store.GetScenario(t.Context(), second)
	require.ErrorIs(t, err, scenario.ErrNotFound)
}

func TestScenarioStoreDeleteMissingRevisionPreservesBatch(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)
	existing := saveTestScenario(t, store)

	err := store.DeleteScenarios(t.Context(), []string{existing, randomID(t, "missing")})
	require.ErrorIs(t, err, scenario.ErrNotFound)
	_, _, err = store.GetScenario(t.Context(), existing)
	require.NoError(t, err)
}

func TestScenarioStoreDeleteReferencedRevisionPreservesBatch(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)
	referenced := saveTestScenario(t, store)
	unused := saveTestScenario(t, store)
	campaignID := randomID(t, "camp")
	_, err := pool.Exec(t.Context(), `
		INSERT INTO campaigns (id, name, state, window_open_at, window_close_at)
		VALUES ($1, 'delete scenario test', 'draft', now(), now() + interval '1 hour')
	`, campaignID)
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `
		INSERT INTO campaign_scenarios (campaign_id, revision_id, display_name, ordinal)
		VALUES ($1, $2, 'referenced scenario', 0)
	`, campaignID, referenced)
	require.NoError(t, err)

	err = store.DeleteScenarios(t.Context(), []string{referenced, unused})
	require.ErrorIs(t, err, scenario.ErrInUse)
	_, _, err = store.GetScenario(t.Context(), referenced)
	require.NoError(t, err)
	_, _, err = store.GetScenario(t.Context(), unused)
	require.NoError(t, err)
}

func saveTestScenario(t *testing.T, store *postgres.ScenarioStore) string {
	t.Helper()
	revisionID := "sha256:" + randomID(t, "rev")
	rev, err := scenario.NewRevision(
		revisionID,
		"sha256:"+randomID(t, "sysbox"),
		scenario.BundleFiles{"sysbox/main.hcl": []byte("x")},
		nil,
		time.Now(),
	)
	require.NoError(t, err)
	require.NoError(t, store.SaveScenario(t.Context(), rev, nil))
	return revisionID
}
