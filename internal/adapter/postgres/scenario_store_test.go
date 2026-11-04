package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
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

func TestScenarioStoreDeletesUnusedRevisionsAtomically(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)
	first := saveTestScenario(t, store)
	second := saveTestScenario(t, store)

	require.NoError(t, store.DeleteScenarios(t.Context(), []string{first, second}))
	listed, err := store.ListScenarios(t.Context())
	require.NoError(t, err)
	for _, row := range listed {
		require.NotContains(t, []string{first, second}, row.RevisionID)
	}
	require.ErrorIs(t, store.DeleteScenarios(t.Context(), []string{first}), scenario.ErrNotFound)
	// No removed revision record remains in the global catalog.
	_, _, err = store.GetScenario(t.Context(), first)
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
	var count int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM scenarios WHERE revision_id=$1`, existing).Scan(&count))
	require.Equal(t, 1, count, "the whole batch must remain available")
}

func TestScenarioStoreDeleteReferencedRevisionPreservesBatch(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewScenarioStore(pool)
	referenced := saveTestScenario(t, store)
	retired := saveTestScenario(t, store)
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
	_, err = pool.Exec(t.Context(), `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal,retired_at) VALUES($1,$2,'historical scenario',1,now())`, campaignID, retired)
	require.NoError(t, err)

	err = store.DeleteScenarios(t.Context(), []string{referenced, retired, unused})
	require.ErrorIs(t, err, scenario.ErrInUse)
	_, _, err = store.GetScenario(t.Context(), referenced)
	require.NoError(t, err)
	_, _, err = store.GetScenario(t.Context(), unused)
	require.NoError(t, err)
	var count int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM scenarios WHERE revision_id=ANY($1)`, []string{referenced, retired, unused}).Scan(&count))
	require.Equal(t, 3, count, "the whole batch must remain available")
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

func TestScenarioStoreRemovesRetiredRevisionAndRestoresIdenticalPublish(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewScenarioStore(pool)
	files := scenario.BundleFiles{
		"sysbox/main.hcl": []byte("# " + randomID(t, "bundle") + "\nresource \"sysbox_node\" \"web\" {}"),
		"metadata.yaml":   []byte("name: restored\ncontestant_view: full\ncontestant_observation: assignment\n"),
	}
	metadata := map[string]string{"name": "restored", "contestant_view": "full", "contestant_observation": "assignment"}
	publisher := publish.New(store, catalogTopologyPublisher{}, publish.ClockFunc(time.Now))
	published, err := publisher.Publish(ctx, files, metadata, []campaign.FlagSpec{{Name: "flag"}})
	require.NoError(t, err)
	id := published.RevisionID
	require.Equal(t, scenario.ComputeDigest(files), id)
	rev, flags, err := store.GetScenario(ctx, id)
	require.NoError(t, err)
	cid := randomID(t, "camp")
	_, err = pool.Exec(ctx, `INSERT INTO campaigns(id,name,state,window_open_at,window_close_at) VALUES($1,'history','open',now(),now()+interval '1 hour')`, cid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal,retired_at) VALUES($1,$2,'historical',0,now())`, cid, id)
	require.NoError(t, err)

	require.NoError(t, store.DeleteScenarios(ctx, []string{id}), "historical membership must not block catalog removal")
	listed, err := store.ListScenarios(ctx)
	require.NoError(t, err)
	for _, row := range listed {
		require.NotEqual(t, id, row.RevisionID)
	}
	_, _, err = store.GetScenario(ctx, id)
	require.ErrorIs(t, err, scenario.ErrNotFound)
	require.ErrorIs(t, store.DeleteScenarios(ctx, []string{id}), scenario.ErrNotFound)

	for range 2 {
		republished, err := publisher.Publish(ctx, files, metadata, flags)
		require.NoError(t, err)
		require.Equal(t, id, republished.RevisionID)
		require.Equal(t, published.Digest, republished.Digest)
	}
	listed, err = store.ListScenarios(ctx)
	require.NoError(t, err)
	count := 0
	for _, row := range listed {
		if row.RevisionID == id {
			count++
			require.Equal(t, rev.Digest, row.Digest)
			require.Equal(t, rev.BundleRef, row.BundleRef)
			require.Equal(t, rev.Metadata, row.Metadata)
		}
	}
	require.Equal(t, 1, count, "identical publishing restores one catalog entry")
	var rows int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM scenarios WHERE revision_id=$1`, id).Scan(&rows))
	require.Equal(t, 1, rows)
	var retired bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT retired_at IS NOT NULL FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`, cid, id).Scan(&retired))
	require.True(t, retired, "publishing must not restore campaign membership")
}

// Only the external Sysbox publisher is stubbed; digest calculation, publish
// orchestration and catalog persistence run through their production code.
type catalogTopologyPublisher struct{}

func (catalogTopologyPublisher) Publish(context.Context, map[string][]byte) (string, error) {
	return "sha256:test-sysbox-revision", nil
}

func TestScenarioStoreDeletesArchivedRevisionPreservingCampaignHistory(t *testing.T) {
	for _, mode := range []campaign.Mode{campaign.ModeOffensive, campaign.ModeAdversarial} {
		t.Run(string(mode), func(t *testing.T) {
			pool, _, cid, revisions, _, key := scenarioChangeCampaign(t, mode)
			ctx := t.Context()
			campaigns := postgres.NewCampaignRepository(pool)
			assignments := postgres.NewAssignmentRepository(pool)
			catalog := postgres.NewScenarioStore(pool)
			scores := postgres.NewScoringStore(pool)
			rows, err := assignments.ListAssignments(ctx, cid)
			require.NoError(t, err)
			require.NotEmpty(t, rows)
			a := rows[0].Assignment
			result, err := scores.Submit(ctx, key, identity.Principal{Kind: identity.Team, SubjectID: a.RedTeamID, CampaignID: cid, TeamID: a.RedTeamID}, a.ID, string(canary.DeriveValue(key, a.ID, a.Generation, "flag")))
			require.NoError(t, err)
			require.Equal(t, "correct", result.Status)
			_, err = lifecycle.New(campaigns, time.Now, time.Minute).Archive(ctx, cid)
			require.NoError(t, err)
			before, err := campaigns.GetCampaignDetail(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, campaign.StateArchived, before.Campaign.State)
			require.Len(t, before.Scenarios, 1)
			require.False(t, before.Scenarios[0].Retired)
			beforeAssignments, err := assignments.ListAssignments(ctx, cid)
			require.NoError(t, err)
			beforeMatches, err := assignments.ListMatches(ctx, cid)
			require.NoError(t, err)
			beforeScores, err := scores.TeamScores(ctx, cid)
			require.NoError(t, err)
			require.EqualValues(t, 100, beforeScores[a.RedTeamID])
			beforeEvents, err := assignments.ListEvents(ctx, a.ID)
			require.NoError(t, err)
			require.NotEmpty(t, beforeEvents)

			require.NoError(t, catalog.DeleteScenarios(ctx, revisions[:1]), "archived campaign rosters must not block global deletion")
			_, _, err = catalog.GetScenario(ctx, revisions[0])
			require.ErrorIs(t, err, scenario.ErrNotFound)
			after, err := campaigns.GetCampaignDetail(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, before, after, "scenario names, IDs, order and team roster remain readable")
			afterAssignments, err := assignments.ListAssignments(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, beforeAssignments, afterAssignments)
			afterMatches, err := assignments.ListMatches(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, beforeMatches, afterMatches)
			afterScores, err := scores.TeamScores(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, beforeScores, afterScores)
			afterEvents, err := assignments.ListEvents(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, beforeEvents, afterEvents)
		})
	}
}

func TestScenarioStoreArchivedReferenceDoesNotBypassLiveReferences(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	catalog := postgres.NewScenarioStore(pool)
	for _, state := range []campaign.State{campaign.StateDraft, campaign.StateCommitted, campaign.StateOpen, campaign.StateClosed} {
		t.Run(string(state), func(t *testing.T) {
			referenced := saveTestScenario(t, catalog)
			unused := saveTestScenario(t, catalog)
			for _, campaignState := range []campaign.State{campaign.StateArchived, state} {
				cid := randomID(t, "camp")
				_, err := pool.Exec(ctx, `INSERT INTO campaigns(id,name,state,window_open_at,window_close_at) VALUES($1,'shared revision',$2,now(),now()+interval '1 hour')`, cid, campaignState)
				require.NoError(t, err)
				_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'shared scenario',0)`, cid, referenced)
				require.NoError(t, err)
			}
			err := catalog.DeleteScenarios(ctx, []string{referenced, unused})
			require.ErrorIs(t, err, scenario.ErrInUse)
			_, _, err = catalog.GetScenario(ctx, unused)
			require.NoError(t, err, "a live reference rejects the whole batch")
			_, _, err = catalog.GetScenario(ctx, referenced)
			require.NoError(t, err)
		})
	}
}
