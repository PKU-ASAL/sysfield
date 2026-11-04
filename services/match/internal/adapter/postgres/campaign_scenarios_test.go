package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

func TestCampaignScenarioEdits(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewCampaignRepository(pool)
	for _, mode := range []campaign.Mode{campaign.ModeOffensive, campaign.ModeAdversarial} {
		t.Run(string(mode), func(t *testing.T) {
			id, r1, r2 := randomID(t, "camp"), randomID(t, "rev"), randomID(t, "rev")
			seedScenario(t, ctx, pool, r1)
			seedScenario(t, ctx, pool, r2)
			require.NoError(t, store.CommitCampaign(ctx, buildcampaign.CampaignCommit{Campaign: campaign.Campaign{ID: id, Name: "test", Mode: mode, State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)}, Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: r1}}}))
			next := []buildcampaign.ScenarioSnapshot{{RevisionID: r2, DisplayName: "new"}, {RevisionID: r1, DisplayName: "old"}}
			require.NoError(t, store.ReplaceScenarios(ctx, id, []string{r1}, next))
			got, err := store.ScenarioSnapshots(ctx, id)
			require.NoError(t, err)
			require.Equal(t, next, got)
			require.ErrorIs(t, store.ReplaceScenarios(ctx, id, []string{r1}, next), buildcampaign.ErrScenariosFrozen)
			require.ErrorIs(t, store.ReplaceScenarios(ctx, id, []string{r2, r1}, nil), buildcampaign.ErrInvalidCampaign)
			require.ErrorIs(t, store.ReplaceScenarios(ctx, id, []string{r2, r1}, []buildcampaign.ScenarioSnapshot{{RevisionID: "missing"}}), buildcampaign.ErrScenarioNotFound)
			// A caller that derived offensive environments from the old roster cannot
			// register a team after a concurrent edit, including an added scenario.
			if mode == campaign.ModeOffensive {
				_, err = store.AddTeam(ctx, id, buildcampaign.TeamSnapshot{ID: randomID(t, "team")}, nil)
				require.ErrorIs(t, err, buildcampaign.ErrScenariosFrozen)
			}
			_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'test')`, id, randomID(t, "team"))
			require.NoError(t, err)
			require.ErrorIs(t, store.ReplaceScenarios(ctx, id, []string{r2, r1}, next), buildcampaign.ErrScenariosFrozen)
			_, err = pool.Exec(ctx, `UPDATE campaigns SET state='open' WHERE id=$1`, id)
			require.NoError(t, err)
			require.ErrorIs(t, store.ReplaceScenarios(ctx, id, []string{r2, r1}, next), buildcampaign.ErrScenariosFrozen)
			var count int
			require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM scenarios WHERE revision_id=ANY($1)`, []string{r1, r2}).Scan(&count))
			require.Equal(t, 2, count)
		})
	}
}

func TestConcurrentCampaignScenarioEditsRejectStaleRoster(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, r1, r2, r3 := randomID(t, "camp"), randomID(t, "rev"), randomID(t, "rev"), randomID(t, "rev")
	for _, r := range []string{r1, r2, r3} {
		seedScenario(t, ctx, pool, r)
	}
	store := postgres.NewCampaignRepository(pool)
	require.NoError(t, store.CommitCampaign(ctx, buildcampaign.CampaignCommit{Campaign: campaign.Campaign{ID: id, Name: "test", Mode: campaign.ModeOffensive, State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)}, Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: r1}}}))
	gate := make(chan struct{})
	results := make(chan error, 2)
	for _, revision := range []string{r2, r3} {
		go func() {
			<-gate
			results <- store.ReplaceScenarios(ctx, id, []string{r1}, []buildcampaign.ScenarioSnapshot{{RevisionID: revision}})
		}()
	}
	close(gate)
	first, second := <-results, <-results
	if first == nil {
		require.ErrorIs(t, second, buildcampaign.ErrScenariosFrozen)
	} else {
		require.ErrorIs(t, first, buildcampaign.ErrScenariosFrozen)
		require.NoError(t, second)
	}
}

// pauseCatalog pauses derivation after the use case has read the old roster.
type pauseScenarioCatalog struct {
	store   *postgres.ScenarioStore
	entered chan struct{}
	resume  chan struct{}
}

func (c *pauseScenarioCatalog) GetScenario(ctx context.Context, id string) (scenario.Revision, []campaign.FlagSpec, error) {
	close(c.entered)
	select {
	case <-c.resume:
	case <-ctx.Done():
		return scenario.Revision{}, nil, ctx.Err()
	}
	return c.store.GetScenario(ctx, id)
}
func TestEnrollmentRejectsRosterChangedDuringDerivation(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, r1, r2 := randomID(t, "camp"), randomID(t, "rev"), randomID(t, "rev")
	seedScenario(t, ctx, pool, r1)
	seedScenario(t, ctx, pool, r2)
	store := postgres.NewCampaignRepository(pool)
	initial := []buildcampaign.ScenarioSnapshot{{RevisionID: r1}}
	require.NoError(t, store.CommitCampaign(ctx, buildcampaign.CampaignCommit{Campaign: campaign.Campaign{ID: id, Name: "test", Mode: campaign.ModeOffensive, State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)}, Scenarios: initial}))
	catalog := &pauseScenarioCatalog{store: postgres.NewScenarioStore(pool), entered: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := buildcampaign.New(catalog, store).AddTeam(ctx, []byte("test-key"), buildcampaign.AddTeamInput{CampaignID: id, TeamID: randomID(t, "team")})
		done <- err
	}()
	<-catalog.entered
	require.NoError(t, store.ReplaceScenarios(ctx, id, []string{r1}, append(initial, buildcampaign.ScenarioSnapshot{RevisionID: r2})))
	close(catalog.resume)
	require.ErrorIs(t, <-done, buildcampaign.ErrScenariosFrozen)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id=$1`, id).Scan(&count))
	require.Zero(t, count)
	// Replaying campaign creation cannot reattach removed revisions.
	require.NoError(t, store.ReplaceScenarios(ctx, id, []string{r1, r2}, []buildcampaign.ScenarioSnapshot{{RevisionID: r2}}))
	require.NoError(t, store.CommitCampaign(ctx, buildcampaign.CampaignCommit{Campaign: campaign.Campaign{ID: id, Name: "test", Mode: campaign.ModeOffensive, State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)}, Scenarios: initial}))
	got, err := store.ScenarioSnapshots(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []buildcampaign.ScenarioSnapshot{{RevisionID: r2}}, got)
}
