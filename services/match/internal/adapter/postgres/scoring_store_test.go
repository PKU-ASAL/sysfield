package postgres_test

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestAgentSubmissionRejectsAssignmentAfterItBecomesInactive(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	issuer := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	subject := issuer
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID, Generation: 0}
	credentialService := credentials.New(postgres.NewSecurityStore(pool))
	token, raw, err := credentialService.Issue(ctx, issuer, credentials.Token{
		Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(30 * time.Minute),
	})
	require.NoError(t, err)
	principal, err := credentialService.Authenticate(ctx, raw)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = scoring.New(postgres.NewScoringStore(pool), []byte("key")).Submit(ctx, principal, f.AssignmentID, "stale")
	require.ErrorIs(t, err, identity.ErrForbidden)
	var result string
	require.NoError(t, pool.QueryRow(ctx, `SELECT result FROM flag_submissions WHERE credential_id=$1 ORDER BY occurred_at DESC LIMIT 1`, token.ID).Scan(&result))
	require.Equal(t, "denied", result)
}

func TestFixedScoringConcurrentAndImmutable(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	cid := randomID(t, "score")
	rev := randomID(t, "rev")
	seedScenario(t, ctx, pool, rev)
	_, err := pool.Exec(ctx, `INSERT INTO campaigns(id,name,state,window_open_at,window_close_at) VALUES($1,'Score test','open',now()-interval '1 hour',now()+interval '1 hour')`, cid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'Example',0)`, cid, rev)
	require.NoError(t, err)
	key := []byte("test-scoring-key")
	for i := 0; i < 3; i++ {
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
	service := scoring.New(postgres.NewScoringStore(pool), key)
	var wg sync.WaitGroup
	results := make(chan scoring.Result, 8)
	failures := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, e := service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: "0", CampaignID: cid, TeamID: "0"}, cid+"0", cid+"0")
			if e != nil {
				failures <- e
			} else {
				results <- r
			}
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
	correct := 0
	for r := range results {
		if r.Status == "correct" {
			correct++
		}
		require.Equal(t, 100, r.AwardedScore)
	}
	require.Equal(t, 1, correct)
	var submittedAt, awardedAt time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT s.occurred_at, a.awarded_at FROM flag_submissions s JOIN score_awards a ON a.assignment_id=s.assignment_id AND a.objective_key=s.objective_key WHERE s.assignment_id=$1 AND s.result='correct'`, cid+"0").Scan(&submittedAt, &awardedAt))
	require.True(t, submittedAt.Equal(awardedAt))
	r, err := service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: "1", CampaignID: cid, TeamID: "1"}, cid+"1", cid+"1")
	require.NoError(t, err)
	require.Equal(t, 100, r.AwardedScore)
	r, err = service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: "2", CampaignID: cid, TeamID: "2"}, cid+"2", cid+"0")
	require.NoError(t, err)
	require.Equal(t, "incorrect", r.Status)
	r, err = service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: "1", CampaignID: cid, TeamID: "1"}, cid+"0", cid+"0")
	require.ErrorIs(t, err, scoring.ErrForbidden)
	standings, err := postgres.NewScoringStore(pool).Standings(ctx, cid)
	require.NoError(t, err)
	require.Len(t, standings, 3)
	require.Equal(t, 0, standings[2].Score)
	require.Nil(t, standings[2].ReachedAt)
	require.Equal(t, cid, standings[2].CampaignID)
	require.Equal(t, "2", standings[2].TeamName)
	require.Equal(t, 100, standings[0].Score)
	require.Equal(t, 100, standings[1].Score)
	history, err := postgres.NewScoringStore(pool).History(ctx, cid)
	require.NoError(t, err)
	require.Len(t, history, 2)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET window_close_at=$2 WHERE id=$1`, cid, time.Now().Add(-time.Minute))
	require.NoError(t, err)
	_, err = service.Submit(ctx, identity.Principal{Kind: identity.Team, SubjectID: "2", CampaignID: cid, TeamID: "2"}, cid+"2", cid+"2")
	require.ErrorIs(t, err, scoring.ErrClosed)
}

func TestSubmissionRejectsArchiveAndFutureStart(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	service := scoring.New(postgres.NewScoringStore(pool), []byte("key"))
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	_, err := pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = service.Submit(ctx, p, f.AssignmentID, "wrong")
	require.ErrorIs(t, err, scoring.ErrClosed)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='open',window_open_at=now()+interval '10 minutes' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = service.Submit(ctx, p, f.AssignmentID, "wrong")
	require.ErrorIs(t, err, scoring.ErrClosed)
	p.TeamID = "foreign"
	_, err = service.Submit(ctx, p, f.AssignmentID, "wrong")
	require.ErrorIs(t, err, identity.ErrForbidden)
}
