package postgres_test

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestResetRotatesCurrentFlagWithoutReopeningAward(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	key := []byte("generation-key")
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	old := canary.DeriveValue(key, f.AssignmentID, 0, "flag")
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, canary.ComputeDigest(key, old))
	require.NoError(t, err)
	principal := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	scores := scoring.New(postgres.NewScoringStore(pool), key)
	r, err := scores.Submit(ctx, principal, f.AssignmentID, string(old))
	require.NoError(t, err)
	require.Equal(t, "correct", r.Status)
	require.Equal(t, 100, r.ScoreDelta)
	repo := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	ok, err := repo.CommitReset(ctx, f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.True(t, ok)
	r, err = scores.Submit(ctx, principal, f.AssignmentID, string(old))
	require.NoError(t, err)
	require.Equal(t, "incorrect", r.Status)
	require.Zero(t, r.ScoreDelta)
	next := canary.DeriveValue(key, f.AssignmentID, 1, "flag")
	r, err = scores.Submit(ctx, principal, f.AssignmentID, string(next))
	require.NoError(t, err)
	require.Equal(t, "already_solved", r.Status)
	require.Zero(t, r.ScoreDelta)
	history, err := scores.Submissions(ctx, principal, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, history.Items, 3)
	require.NotNil(t, history.Items[0].Checkpoint)
	require.Equal(t, 1, *history.Items[0].Checkpoint)
	require.Nil(t, history.Items[1].Checkpoint)
	require.NotNil(t, history.Items[2].Checkpoint)
	require.Equal(t, 1, *history.Items[2].Checkpoint)
	require.Equal(t, "already_solved", history.Items[0].Status)
	require.Equal(t, 1, *history.Items[0].Generation)
	require.Equal(t, "incorrect", history.Items[1].Status)
	require.Equal(t, "correct", history.Items[2].Status)
	require.Equal(t, 0, *history.Items[2].Generation)
	standings, err := postgres.NewScoringStore(pool).TeamScores(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, 100, standings[f.TeamID])
	candidates, err := repo.ListCanaryCandidates(ctx)
	require.NoError(t, err)
	_, _, found := canary.Identify(key, old, candidates)
	require.False(t, found)
	_, _, found = canary.Identify(key, next, candidates)
	require.True(t, found)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM flag_instances WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Equal(t, 2, count)
	ok, err = repo.CommitReset(ctx, f.AssignmentID, 1, 2, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM flag_instances WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Equal(t, 2, count)
}

func TestResetFlagFailureRollsBackGenerationAndAudit(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	key := []byte("rollback-key")
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	// A conflicting future instance makes the actual insert fail, after the CAS.
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances VALUES($1,1,'flag','generation-v1',repeat('a',64))`, f.AssignmentID)
	require.NoError(t, err)
	repo := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	ok, err := repo.CommitReset(ctx, f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.Error(t, err)
	require.False(t, ok)
	row, err := repo.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, 0, row.Assignment.Generation)
	require.EqualValues(t, 1, row.Version)
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_events WHERE assignment_id=$1`, f.AssignmentID).Scan(&n))
	require.Zero(t, n)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_subnets WHERE assignment_id=$1`, f.AssignmentID).Scan(&n))
	require.Zero(t, n)
}

func TestUnsolvedOldFlagRejectedAndAutomaticRebuildRotates(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	key := []byte("rebuild-key")
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET active=true,canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	old := canary.DeriveValue(key, f.AssignmentID, 0, "flag")
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, canary.ComputeDigest(key, old))
	require.NoError(t, err)
	repo := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	ok, err := repo.CommitRebuild(ctx, f.AssignmentID, 1, 1, reconcile.NewRebuildEvent(f.AssignmentID, time.Now(), 1))
	require.NoError(t, err)
	require.True(t, ok)
	principal := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	scores := scoring.New(postgres.NewScoringStore(pool), key)
	r, err := scores.Submit(ctx, principal, f.AssignmentID, string(old))
	require.NoError(t, err)
	require.Equal(t, "incorrect", r.Status)
	require.Zero(t, r.ScoreDelta)
	// Creation can fail after the generation transaction. Never revive G0.
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='failed' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	r, err = scores.Submit(ctx, principal, f.AssignmentID, string(old))
	require.NoError(t, err)
	require.Equal(t, "incorrect", r.Status)
	require.Zero(t, r.ScoreDelta)
	r, err = scores.Submit(ctx, principal, f.AssignmentID, string(canary.DeriveValue(key, f.AssignmentID, 1, "flag")))
	require.NoError(t, err)
	require.Equal(t, "correct", r.Status)
	require.Equal(t, 100, r.ScoreDelta)
}

func TestSubmissionAndResetSerializeAtGenerationCommit(t *testing.T) {
	for _, first := range []string{"submit", "reset"} {
		t.Run(first, func(t *testing.T) {
			pool := testPool(t)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			key := []byte("interleaving-key")
			f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
			_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
			require.NoError(t, err)
			old := canary.DeriveValue(key, f.AssignmentID, 0, "flag")
			_, err = pool.Exec(ctx, `INSERT INTO flag_instances VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, canary.ComputeDigest(key, old))
			require.NoError(t, err)
			principal := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
			repo := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
			scores := scoring.New(postgres.NewScoringStore(pool), key)
			blocker, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer blocker.Rollback(context.Background())
			var pid int
			require.NoError(t, blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
			_, err = blocker.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, f.AssignmentID)
			require.NoError(t, err)
			name := strings.ReplaceAll(randomID(t, "flag_pause"), "-", "_")
			table := "scoring_events"
			if first == "reset" {
				table = "flag_instances"
			}
			_, err = pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.assignment_id='%s' THEN PERFORM pg_advisory_xact_lock(hashtext(NEW.assignment_id)); END IF; RETURN NEW; END $$; CREATE TRIGGER %s BEFORE INSERT ON %s FOR EACH ROW EXECUTE FUNCTION %s()`, name, f.AssignmentID, name, table, name))
			require.NoError(t, err)
			defer func() {
				_, e := pool.Exec(context.Background(), fmt.Sprintf(`DROP TRIGGER %s ON %s; DROP FUNCTION %s()`, name, table, name))
				require.NoError(t, e)
			}()
			type submission struct {
				result scoring.Result
				err    error
			}
			submitted := make(chan submission, 1)
			resetDone := make(chan error, 1)
			submit := func() {
				r, e := scores.Submit(ctx, principal, f.AssignmentID, string(old))
				submitted <- submission{r, e}
			}
			reset := func() {
				ok, e := repo.CommitReset(ctx, f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
				if e == nil && !ok {
					e = fmt.Errorf("reset lost CAS")
				}
				resetDone <- e
			}
			if first == "submit" {
				go submit()
			} else {
				go reset()
			}
			var firstPID int
			require.Eventually(t, func() bool {
				return pool.QueryRow(ctx, `SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)) LIMIT 1`, pid).Scan(&firstPID) == nil
			}, 5*time.Second, 10*time.Millisecond)
			if first == "submit" {
				go reset()
			} else {
				go submit()
			}
			require.Eventually(t, func() bool {
				var b bool
				e := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, firstPID).Scan(&b)
				return e == nil && b
			}, 5*time.Second, 10*time.Millisecond)
			require.NoError(t, blocker.Rollback(ctx))
			require.NoError(t, <-resetDone)
			got := <-submitted
			require.NoError(t, got.err)
			if first == "submit" {
				require.Equal(t, "correct", got.result.Status)
				require.Equal(t, 100, got.result.ScoreDelta)
			} else {
				require.Equal(t, "incorrect", got.result.Status)
				require.Zero(t, got.result.ScoreDelta)
			}
		})
	}
}

func TestRotationWithoutKeyFailsClosed(t *testing.T) {
	pool := testPool(t)
	f := seedFixture(t, t.Context(), pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(t.Context(), `UPDATE assignments SET canary_variable='[{"name":"flag"}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	repo := postgres.NewAssignmentRepository(pool)
	ok, err := repo.CommitReset(t.Context(), f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.Error(t, err)
	require.False(t, ok)
	row, err := repo.GetAssignment(t.Context(), f.AssignmentID)
	require.NoError(t, err)
	require.Zero(t, row.Assignment.Generation)
	require.EqualValues(t, 1, row.Version)
}
