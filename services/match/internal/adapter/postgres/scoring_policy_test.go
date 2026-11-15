package postgres_test

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	core "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"github.com/stretchr/testify/require"
	"sort"
	"sync"
	"testing"
	"time"
)

func TestLockedScoringConcurrentDuplicateAndRollback(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	cid := randomID(t, "score")
	rev := randomID(t, "rev")
	seedScenario(t, ctx, pool, rev)
	_, err := pool.Exec(ctx, `INSERT INTO campaigns(id,name,state,window_open_at,window_close_at) VALUES($1,'Score test','committed',now()-interval '1 hour',now()+interval '1 hour')`, cid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'Example',0)`, cid, rev)
	require.NoError(t, err)
	key := []byte("test-scoring-key")
	for i := 0; i < 12; i++ {
		team := fmt.Sprint(i)
		aid := cid + team
		_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, cid, team)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,canary_variable) VALUES($1,$2,$3,$4,$1,'test',now()+interval '1 hour','[{"name":"flag","value":100}]')`, aid, cid, team, rev)
		require.NoError(t, err)
		seedMatch(t, ctx, pool, aid, cid, team)
		_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'flag','generation-v1',$2)`, aid, string(canary.ComputeDigest(key, canary.Value(aid))))
		require.NoError(t, err)
	}

	policy := core.Policy{Mode: "locked_exponential", MinimumPercent: 90, HalfLifeTeams: 5}
	opened, err := postgres.NewCampaignRepository(pool).OpenCampaign(ctx, cid, 1, time.Now().Add(time.Hour), policy)
	require.NoError(t, err)
	require.True(t, opened)
	c, _, err := postgres.NewCampaignRepository(pool).GetCampaign(ctx, cid)
	require.NoError(t, err)
	require.Equal(t, policy, core.Policy(c.ScoringPolicy))
	_, err = pool.Exec(ctx, `UPDATE campaigns SET scoring_policy='{"mode":"fixed","minimum_percent":0,"half_life_teams":0}' WHERE id=$1`, cid)
	require.Error(t, err)
	service := scoring.New(postgres.NewScoringStore(pool), key)
	submit := func(team string) (scoring.Result, error) {
		return service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: team, TeamID: team, CampaignID: cid}, cid+team, cid+team)
	}
	// Force only the final audit insertion to fail: every earlier write must roll back.
	constraint := "reject_" + cid
	_, err = pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE flag_submissions ADD CONSTRAINT %q CHECK(campaign_id <> '%s')`, constraint, cid))
	require.NoError(t, err)
	_, err = submit("0")
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM scoring_objective_solves WHERE campaign_id=$1`, cid).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM score_awards WHERE campaign_id=$1`, cid).Scan(&count))
	require.Zero(t, count)
	_, err = pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE flag_submissions DROP CONSTRAINT %q`, constraint))
	require.NoError(t, err)
	var wg sync.WaitGroup
	scores := make(chan int, 12)
	failures := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r, e := submit(fmt.Sprint(i))
			if e != nil {
				failures <- e
			} else {
				scores <- r.AwardedScore
			}
		}(i)
	}
	wg.Wait()
	close(scores)
	close(failures)
	for e := range failures {
		require.NoError(t, e)
	}
	got := []int{}
	for score := range scores {
		got = append(got, score)
	}
	sort.Ints(got)
	expected := []int{}
	for i := 0; i < 12; i++ {
		a, e := policy.Award(100, i)
		require.NoError(t, e)
		expected = append(expected, a.Score)
	}
	sort.Ints(expected)
	require.Equal(t, expected, got)
	require.NoError(t, pool.QueryRow(ctx, `SELECT solves FROM scoring_objective_counters WHERE campaign_id=$1`, cid).Scan(&count))
	require.Equal(t, 12, count)
	for i := 0; i < 12; i++ {
		team := fmt.Sprint(i)
		r, e := submit(team)
		require.NoError(t, e)
		require.Equal(t, "already_solved", r.Status)
		var locked int
		require.NoError(t, pool.QueryRow(ctx, `SELECT awarded_score FROM scoring_objective_solves WHERE campaign_id=$1 AND team_id=$2`, cid, team).Scan(&locked))
		require.Equal(t, locked, r.AwardedScore)
	}
	require.NoError(t, pool.QueryRow(ctx, `SELECT solves FROM scoring_objective_counters WHERE campaign_id=$1`, cid).Scan(&count))
	require.Equal(t, 12, count)
	// A new generation accepts only the new flag but preserves the original award.
	_, err = pool.Exec(ctx, `UPDATE assignments SET generation=1 WHERE id=$1`, cid+"0")
	require.NoError(t, err)
	newFlag := canary.DeriveValue(key, cid+"0", 1, "flag")
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,1,'flag','generation-v1',$2)`, cid+"0", string(canary.ComputeDigest(key, newFlag)))
	require.NoError(t, err)
	p := identity.Principal{Kind: identity.Team, SubjectID: "0", TeamID: "0", CampaignID: cid}
	stale, err := service.Submit(ctx, p, cid+"0", cid+"0")
	require.NoError(t, err)
	require.Equal(t, "incorrect", stale.Status)
	repeated, err := service.Submit(ctx, p, cid+"0", string(newFlag))
	require.NoError(t, err)
	require.Equal(t, "already_solved", repeated.Status)
	require.NoError(t, pool.QueryRow(ctx, `SELECT solves FROM scoring_objective_counters WHERE campaign_id=$1`, cid).Scan(&count))
	require.Equal(t, 12, count)

}
