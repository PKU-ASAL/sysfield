package postgres_test

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestMultipleFlagsProgressAndDuplicate(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	key := []byte("test-key")
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"first","value":100},{"name":"second","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	for _, name := range []string{"first", "second"} {
		_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,$2,'generation-v1',$3)`, f.AssignmentID, name, string(canary.ComputeDigest(key, canary.Value(name))))
		require.NoError(t, err)
	}
	s := scoring.New(postgres.NewScoringStore(pool), key)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	progress, err := s.Progress(ctx, p, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, progress.Items, 2)
	require.Equal(t, 0, progress.Solved)
	for _, value := range []string{"first", "second"} {
		r, err := s.Submit(ctx, p, f.AssignmentID, value)
		require.NoError(t, err)
		require.Equal(t, "correct", r.Status)
	}
	r, err := s.Submit(ctx, p, f.AssignmentID, "first")
	require.NoError(t, err)
	require.Equal(t, "already_solved", r.Status)
	progress, err = s.Progress(ctx, p, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, 2, progress.Solved)
	require.Equal(t, 200, progress.Score)
	p.TeamID = "foreign"
	_, err = s.Progress(ctx, p, f.AssignmentID)
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestProgressRechecksUserMembershipAndDoesNotExposeFlags(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var userID string
	err := pool.QueryRow(ctx, `INSERT INTO users(name) VALUES($1) RETURNING id`, "Test").Scan(&userID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, userID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"secret_internal_checkpoint","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	s := scoring.New(postgres.NewScoringStore(pool), nil)
	p := identity.Principal{Kind: identity.User, SubjectID: userID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	result, err := s.Progress(ctx, p, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, result.Items, 1)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "secret_internal_checkpoint")
	require.NotContains(t, string(raw), "digest")
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=NULL WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = s.Progress(ctx, p, f.AssignmentID)
	require.ErrorIs(t, err, identity.ErrForbidden)
	_, err = s.Progress(ctx, p, "missing-assignment")
	require.ErrorIs(t, err, scoring.ErrNotFound)
}
