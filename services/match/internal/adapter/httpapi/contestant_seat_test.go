package httpapi

import (
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestContestantSeatRoleUsesFinalizedAssignmentSeats(t *testing.T) {
	a := campaign.Assignment{RedTeamID: "red", BlueTeamID: "blue"}
	require.Equal(t, "red", contestantSeatRole(a, "red"))
	require.Equal(t, "blue", contestantSeatRole(a, "blue"))
	require.Empty(t, contestantSeatRole(a, "other"))
	require.Empty(t, contestantSeatRole(campaign.Assignment{TeamID: "red"}, "red"))
}
