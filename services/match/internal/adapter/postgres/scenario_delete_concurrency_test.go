package postgres_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// A deleting transaction can own A while a campaign submitted in B,A order
// starts. The campaign must wait for A without owning B, otherwise the deletion
// cannot acquire B and the two operations deadlock.
func TestCampaignScenarioLocksFollowDeletionOrder(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	store := postgres.NewScenarioStore(pool)
	ids := []string{saveTestScenario(t, store), saveTestScenario(t, store)}
	slices.Sort(ids)
	blocker, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer blocker.Rollback(context.Background())
	var blockerPID int
	require.NoError(t, blocker.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&blockerPID))
	_, err = blocker.Exec(ctx, "SELECT revision_id FROM scenarios WHERE revision_id=$1 FOR UPDATE", ids[0])
	require.NoError(t, err)
	commit := buildcampaign.CampaignCommit{
		Campaign:  campaign.Campaign{Mode: campaign.ModeOffensive, ID: randomID(t, "lock-order"), Name: "lock order", State: campaign.StateCommitted, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)},
		Scenarios: []buildcampaign.ScenarioSnapshot{{RevisionID: ids[1], DisplayName: "B"}, {RevisionID: ids[0], DisplayName: "A"}},
	}
	done := make(chan error, 1)
	go func() { done <- postgres.NewCampaignRepository(pool).CommitCampaign(ctx, commit) }()
	require.Eventually(t, func() bool {
		var waiting bool
		err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))", blockerPID).Scan(&waiting)
		return err == nil && waiting
	}, 5*time.Second, 10*time.Millisecond)
	_, err = blocker.Exec(ctx, "SELECT revision_id FROM scenarios WHERE revision_id=$1 FOR UPDATE NOWAIT", ids[1])
	require.NoError(t, err, "campaign must not hold B while waiting on earlier A")
	require.NoError(t, blocker.Rollback(ctx))
	require.NoError(t, <-done)
	snapshots, err := postgres.NewCampaignRepository(pool).ScenarioSnapshots(ctx, commit.Campaign.ID)
	require.NoError(t, err)
	require.Equal(t, commit.Scenarios, snapshots, "lock ordering must preserve displayed scenario order")
	require.ErrorIs(t, store.DeleteScenarios(ctx, ids), scenario.ErrInUse)
}
