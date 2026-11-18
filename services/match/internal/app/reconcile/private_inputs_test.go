package reconcile

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
)

type privateInputMap map[string]string

func (p privateInputMap) Inputs(context.Context, string, string) (map[string]string, error) {
	return p, nil
}

func TestPrivateInputsAreReconstructedAndDigestFencesRotation(t *testing.T) {
	a := campaign.Assignment{ID: "assign", CampaignID: "camp", TeamID: "team", ScenarioRevisionID: "scenario", RuntimeRevision: "bundle", Generation: 1}
	record := AssignmentRecord{Assignment: a}
	l := Loop{store: generationInputStore{record: record}, runtimeInputs: privateInputMap{"db_password": "original-test-value"}}
	admitted, err := l.applyInputs(t.Context(), record, 7)
	require.NoError(t, err)
	require.Equal(t, "original-test-value", admitted["db_password"])
	topology, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	op := RuntimeOperation{ID: "op", AssignmentID: a.ID, Generation: 0, Topology: topology, Revision: a.RuntimeRevision, Intent: RuntimeIntentApply, Status: RuntimeStatusPending, InputDigest: ApplyInputDigest(admitted)}
	replay, err := l.reconstructApplyInputs(t.Context(), op)
	require.NoError(t, err)
	require.Equal(t, admitted, replay)
	l.runtimeInputs = privateInputMap{"db_password": "rotated-test-value"}
	store := &applyMemoryStore{memoryRuntimeOperationStore{op: op}}
	probe := &applyProbe{}
	executor := NewApplyOperationExecutor(store, probe, l.reconstructApplyInputs)
	require.Error(t, executor.Step(t.Context(), "op"))
	require.Empty(t, probe.requests)
}

func TestPrivateInputsCannotReplaceAllocatorOrFlags(t *testing.T) {
	record := AssignmentRecord{Assignment: campaign.Assignment{CanaryFlags: []campaign.FlagSpec{{Name: "flag"}}}}
	for _, name := range []string{"team_index", "flag"} {
		l := Loop{masterKey: []byte("test-key"), runtimeInputs: privateInputMap{name: "must-not-be-accepted"}}
		values, err := l.applyInputs(t.Context(), record, 2)
		require.Error(t, err)
		require.Nil(t, values)
		require.NotContains(t, err.Error(), "must-not-be-accepted")
	}
}
