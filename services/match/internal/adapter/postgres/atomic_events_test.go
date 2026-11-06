package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestReadyCommitPersistsLifecycleEvent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	ok, err := postgres.NewAssignmentRepository(pool, 3).CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
	require.NoError(t, err)
	require.True(t, ok)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM assignment_events WHERE assignment_id=$1", f.AssignmentID).Scan(&count))
	require.Equal(t, 1, count, "terminal state and its event must commit together")
}

func failureEvent(t *testing.T, id string, class campaign.FailureClass, message string) reconcile.Event {
	t.Helper()
	event, err := reconcile.NewFailureEvent(id, time.Now(), "gone", class, message, false, nil)
	require.NoError(t, err)
	return event
}

func TestLifecycleCommitsAreAtomic(t *testing.T) {
	for _, kind := range []string{"ready", "failed", "abandoned", "destroyed", "rebuild"} {
		for _, reject := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/reject=%v", kind, reject), func(t *testing.T) {
				pool := testPool(t)
				ctx := context.Background()
				state := campaign.StateOpen
				if kind == "abandoned" || kind == "destroyed" {
					state = campaign.StateArchived
				}
				f := seedFixture(t, ctx, pool, state, time.Now().Add(time.Hour))
				store := postgres.NewAssignmentRepository(pool, 3)
				// Allocate before archiving; ReserveSubnet correctly rejects archived campaigns.
				_, err := pool.Exec(ctx, "UPDATE campaigns SET state='open' WHERE id=$1", f.CampaignID)
				require.NoError(t, err)
				_, err = store.ReserveSubnet(ctx, f.AssignmentID, 0)
				require.NoError(t, err)
				_, err = pool.Exec(ctx, "UPDATE campaigns SET state=$2 WHERE id=$1", f.CampaignID, state)
				require.NoError(t, err)
				event := reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging")
				switch kind {
				case "failed", "abandoned":
					event = failureEvent(t, f.AssignmentID, campaign.FailureAbandoned, "test failure")
				case "destroyed":
					event = reconcile.NewDestroyedEvent(f.AssignmentID, time.Now(), "ready", false)
				case "rebuild":
					event = reconcile.NewRebuildEvent(f.AssignmentID, time.Now(), 1)
				}
				commit := func(version int64, event reconcile.Event) (bool, error) {
					switch kind {
					case "failed":
						return store.CommitFailed(ctx, f.AssignmentID, version, campaign.FailureAbandoned, "test failure", event)
					case "abandoned":
						return store.CommitAbandoned(ctx, f.AssignmentID, version, campaign.FailureAbandoned, "test failure", event)
					case "destroyed":
						return store.CommitDestroyed(ctx, f.AssignmentID, version, event)
					case "rebuild":
						return store.CommitRebuild(ctx, f.AssignmentID, version, 1, event)
					default:
						return store.CommitReady(ctx, f.AssignmentID, version, event)
					}
				}
				snapshot := func() string {
					var raw string
					require.NoError(t, pool.QueryRow(ctx, `SELECT jsonb_build_object(
       'assignment',(SELECT to_jsonb(a) FROM assignments a WHERE id=$1),
       'subnets',(SELECT jsonb_agg(to_jsonb(s) ORDER BY generation) FROM assignment_subnets s WHERE assignment_id=$1),
       'cleanup',(SELECT to_jsonb(c) FROM assignment_cleanup c WHERE assignment_id=$1),
       'runtime',(SELECT jsonb_agg(to_jsonb(o) ORDER BY operation_key) FROM assignment_runtime_operations o WHERE assignment_id=$1),
       'events',(SELECT jsonb_agg(to_jsonb(e)) FROM assignment_events e WHERE assignment_id=$1))::text`, f.AssignmentID).Scan(&raw))
					return raw
				}
				before := snapshot()
				ok, err := commit(1, reconcile.Event{})
				require.Error(t, err)
				require.False(t, ok)
				require.Equal(t, before, snapshot())
				wrong := event
				wrong.AssignmentID = "wrong-assignment"
				ok, err = commit(1, wrong)
				require.Error(t, err)
				require.False(t, ok)
				require.Equal(t, before, snapshot())
				if reject {
					// The trigger fails the actual INSERT after state/subnet/cleanup updates.
					name := strings.ReplaceAll(randomID(t, "reject_event"), "-", "_")
					_, err = pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.assignment_id = '%s' THEN RAISE EXCEPTION 'injected ledger failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER %s BEFORE INSERT ON assignment_events FOR EACH ROW EXECUTE FUNCTION %s()`, name, f.AssignmentID, name, name))
					require.NoError(t, err)
					t.Cleanup(func() {
						_, err := pool.Exec(context.Background(), fmt.Sprintf("DROP TRIGGER %s ON assignment_events; DROP FUNCTION %s()", name, name))
						require.NoError(t, err)
					})
				}
				ok, err = commit(1, event)
				if reject {
					require.ErrorContains(t, err, "injected ledger failure")
					require.False(t, ok)
					require.Equal(t, before, snapshot(), "event insertion failure must roll back all lifecycle changes")
					return
				}
				require.NoError(t, err)
				require.True(t, ok)
				after := snapshot()
				var count int
				require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM assignment_events WHERE assignment_id=$1", f.AssignmentID).Scan(&count))
				require.Equal(t, 1, count)
				ok, err = commit(1, event)
				require.NoError(t, err)
				require.False(t, ok)
				require.Equal(t, after, snapshot(), "CAS loser must neither update state nor append event")
			})
		}
	}
}

func TestConcurrentReadyCommitsAppendOnlyWinningEvent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewAssignmentRepository(pool, 3)
	type result struct {
		ok  bool
		err error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			ok, err := store.CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
			results <- result{ok, err}
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		r := <-results
		require.NoError(t, r.err)
		if r.ok {
			winners++
		}
	}
	require.Equal(t, 1, winners)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM assignment_events WHERE assignment_id=$1", f.AssignmentID).Scan(&count))
	require.Equal(t, 1, count)
}
