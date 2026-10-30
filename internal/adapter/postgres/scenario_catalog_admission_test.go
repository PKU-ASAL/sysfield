package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// All roster admission paths must recheck catalog availability in their write
// transaction, even when the caller already resolved immutable revision data.
func TestScenarioCatalogRemovalSerializesWithAdmission(t *testing.T) {
	for _, operation := range []string{"create", "replace", "import"} {
		for _, order := range []string{"removal-first", "admission-first", "concurrent"} {
			t.Run(operation+"/"+order, func(t *testing.T) {
				pool := testPool(t)
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				catalog := postgres.NewScenarioStore(pool)
				repo := postgres.NewCampaignRepository(pool)
				id := saveTestScenario(t, catalog)
				base := saveTestScenario(t, catalog)
				cid := randomID(t, "admission")
				commit := buildcampaign.CampaignCommit{
					Campaign:  campaign.Campaign{ID: cid, Name: "catalog admission", Mode: campaign.ModeOffensive, State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)},
					Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: id, DisplayName: "candidate"}},
				}
				if operation != "create" {
					initial := commit
					initial.Scenarios = []buildcampaign.ScenarioSnapshot{{RevisionID: base, DisplayName: "base"}}
					require.NoError(t, repo.CommitCampaign(ctx, initial))
				}
				version := int64(0)
				if operation == "import" {
					version = scenarioChangeVersion(t, pool, cid)
				}
				admit := func() error {
					switch operation {
					case "create":
						return repo.CommitCampaign(ctx, commit)
					case "replace":
						return repo.ReplaceScenarios(ctx, cid, []string{base}, commit.Scenarios)
					default:
						_, err := repo.ImportScenarios(ctx, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: version, IdempotencyKey: "import", Policy: "restore"}, commit.Scenarios, nil)
						return err
					}
				}
				remove := func() error { return catalog.DeleteScenarios(ctx, []string{id}) }
				switch order {
				case "removal-first":
					require.NoError(t, remove())
					require.ErrorIs(t, admit(), buildcampaign.ErrScenarioNotFound)
					var references int
					require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`, cid, id).Scan(&references))
					require.Zero(t, references)
				case "admission-first":
					require.NoError(t, admit())
					require.ErrorIs(t, remove(), scenario.ErrInUse)
				case "concurrent":
					start := make(chan struct{})
					admitted, removed := make(chan error, 1), make(chan error, 1)
					go func() { <-start; admitted <- admit() }()
					go func() { <-start; removed <- remove() }()
					close(start)
					admitErr, removeErr := <-admitted, <-removed
					if admitErr == nil {
						require.ErrorIs(t, removeErr, scenario.ErrInUse)
					} else {
						require.NoError(t, removeErr)
						require.ErrorIs(t, admitErr, buildcampaign.ErrScenarioNotFound)
					}
				}
			})
		}
	}
}
