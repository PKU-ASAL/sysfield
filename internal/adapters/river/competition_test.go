package river

import (
	"context"
	"testing"

	"github.com/riverqueue/river"
	"github.com/stretchr/testify/require"
)

func TestCompetitionPreparationJobsUseStableIdentityAndUniqueArgs(t *testing.T) {
	args := PrepareCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", ItemID: "item-a"}
	require.Equal(t, "prepare_competition_item", args.Kind())
	require.True(t, args.InsertOpts().UniqueOpts.ByArgs)
	replace := ReplaceCompetitionArgs{CompetitionID: "competition-a", PreparationID: "preparation-a", ItemID: "item-a", Attempt: 2}
	require.Equal(t, "replace_competition_item", replace.Kind())
	require.True(t, replace.InsertOpts().UniqueOpts.ByArgs)
}

func TestCompetitionItemWorkerReloadsIdentityAfterRestart(t *testing.T) {
	var got PrepareCompetitionArgs
	worker := NewCompetitionItemWorker(func(_ context.Context, args PrepareCompetitionArgs) error { got = args; return nil })
	job := &river.Job[PrepareCompetitionArgs]{Args: PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i"}}
	require.NoError(t, worker.Work(context.Background(), job))
	require.Equal(t, PrepareCompetitionArgs{CompetitionID: "c", PreparationID: "p", ItemID: "i"}, got)
}
