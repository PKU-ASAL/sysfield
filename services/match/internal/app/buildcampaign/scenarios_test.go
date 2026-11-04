package buildcampaign_test

import (
	"context"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"github.com/stretchr/testify/require"
)

func TestUpdateScenariosValidatesAndResolves(t *testing.T) {
	store := &fakeStore{}
	catalog := catalogWith(nil)
	usecase := buildcampaign.New(catalog, store)
	for _, inputs := range [][]buildcampaign.ScenarioInput{nil, {{RevisionID: ""}}, {{RevisionID: "sha256:rev1"}, {RevisionID: "sha256:rev1"}}} {
		require.ErrorIs(t, usecase.UpdateScenarios(context.Background(), "camp", nil, inputs), buildcampaign.ErrInvalidCampaign)
	}
	require.ErrorIs(t, usecase.UpdateScenarios(context.Background(), "camp", nil, []buildcampaign.ScenarioInput{{RevisionID: "missing"}}), buildcampaign.ErrScenarioNotFound)
	require.NoError(t, usecase.UpdateScenarios(context.Background(), "camp", nil, []buildcampaign.ScenarioInput{{RevisionID: "sha256:rev1", DisplayName: "题目"}}))
	require.Equal(t, "题目", store.snapshots[0].DisplayName)
}
