package postgres_test

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConcurrentSubmissionsHaveOneAwardAndCompleteAudit(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	key := []byte(strings.Repeat("k", 32))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"a","value":10}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'a','generation-v1',$2)`, f.AssignmentID, string(canary.ComputeDigest(key, "correct")))
	require.NoError(t, err)
	store := postgres.NewScoringStore(pool)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 16 {
		wg.Add(1)
		go func() { defer wg.Done(); _, err := store.Submit(ctx, key, p, f.AssignmentID, "correct"); errs <- err }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	_, err = store.Submit(ctx, key, p, f.AssignmentID, "wrong")
	require.NoError(t, err)
	var count, awards int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM flag_submissions WHERE campaign_id=$1`, f.CampaignID).Scan(&count))
	require.Equal(t, 17, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM score_awards WHERE campaign_id=$1`, f.CampaignID).Scan(&awards))
	require.Equal(t, 1, awards)
}

func TestAuditInsertFailureRollsBackAward(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	key := []byte("audit-key")
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"a","value":10}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'a','generation-v1',$2)`, f.AssignmentID, string(canary.ComputeDigest(key, "secret")))
	require.NoError(t, err)
	// Reject this campaign at the audit insert, after award insertion.
	_, err = pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE flag_submissions ADD CONSTRAINT audit_test_subject CHECK(campaign_id<>'%s')`, f.CampaignID))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `ALTER TABLE flag_submissions DROP CONSTRAINT IF EXISTS audit_test_subject`)
	})
	_, err = postgres.NewScoringStore(pool).Submit(ctx, key, identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, TeamID: f.TeamID, CampaignID: f.CampaignID}, f.AssignmentID, "secret")
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM score_awards WHERE campaign_id=$1`, f.CampaignID).Scan(&count))
	require.Zero(t, count)
}

func TestDistributedSubmissionLoad(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	key := []byte("load-test-key")
	store := postgres.NewScoringStore(pool)
	fixtures := []fixture{}
	for range 8 {
		f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
		_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"goal","value":1}]' WHERE id=$1`, f.AssignmentID)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'goal','generation-v1',$2)`, f.AssignmentID, string(canary.ComputeDigest(key, canary.Value(f.AssignmentID))))
		require.NoError(t, err)
		fixtures = append(fixtures, f)
	}
	start := time.Now()
	var wg sync.WaitGroup
	results := make(chan time.Duration, 64)
	errs := make(chan error, 64)
	for _, f := range fixtures {
		for range 8 {
			wg.Add(1)
			go func(f fixture) {
				defer wg.Done()
				started := time.Now()
				_, err := store.Submit(ctx, key, identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, TeamID: f.TeamID, CampaignID: f.CampaignID}, f.AssignmentID, f.AssignmentID)
				results <- time.Since(started)
				errs <- err
			}(f)
		}
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	elapsed := time.Since(start)
	max := time.Duration(0)
	for duration := range results {
		if duration > max {
			max = duration
		}
	}
	t.Logf("8 teams / 64 concurrent attempts: elapsed=%s throughput=%.1f/s max=%s pool_wait=%s", elapsed, 64/elapsed.Seconds(), max, pool.Stat().AcquireDuration())
}
