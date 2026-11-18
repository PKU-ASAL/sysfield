package reconcile

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"github.com/stretchr/testify/require"
	"testing"
)

type generationInputStore struct {
	AssignmentStore
	record AssignmentRecord
}

func (s generationInputStore) LoadCandidate(context.Context, string) (AssignmentRecord, bool, error) {
	return s.record, true, nil
}
func (s generationInputStore) ReadSubnet(context.Context, string, int) (int, error) { return 7, nil }

func TestApplyRecoveryUsesJournalGenerationAfterReset(t *testing.T) {
	key := []byte("recovery-key")
	a := campaign.Assignment{ID: "assign", CampaignID: "camp", TeamID: "team", ScenarioRevisionID: "rev", RuntimeRevision: "bundle", Generation: 2, CanaryFlags: []campaign.FlagSpec{{Name: "flag"}}}
	topology, err := campaign.DeriveTopologyName(a.CampaignID, a.TeamID, a.ScenarioRevisionID, 1)
	require.NoError(t, err)
	l := Loop{store: generationInputStore{record: AssignmentRecord{Assignment: a}}, masterKey: key}
	inputs, err := l.reconstructApplyInputs(t.Context(), RuntimeOperation{AssignmentID: a.ID, Generation: 1, Topology: topology, Revision: a.RuntimeRevision})
	require.NoError(t, err)
	require.Equal(t, string(canary.DeriveValue(key, a.ID, 1, "flag")), inputs["flag"])
	require.NotEqual(t, string(canary.DeriveValue(key, a.ID, 2, "flag")), inputs["flag"])
	require.Equal(t, "7", inputs["team_index"])
}
