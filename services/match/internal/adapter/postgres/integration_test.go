// integration_test.go exercises Store against a real PostgreSQL, gated on
// SYSFIELD_TEST_DATABASE_URL. docs/concepts/architecture.md 第八节 names the exact
// failure this gate exists to prevent: the previous system's store tests
// were gated on the same idea of an env var, but CI never set it, so the
// persistence layer had zero coverage — that is how a hardcoded 2×2 matrix
// and a mis-mapped error both reached production undetected. Here the
// variable is wired into .gitea/workflows/test.yaml alongside a postgres
// service, so these tests are not merely skippable — they actually run in
// CI.
package postgres_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

const testDatabaseURLEnv = "SYSFIELD_TEST_DATABASE_URL"

// testPool connects to SYSFIELD_TEST_DATABASE_URL and runs every pending
// migration, or skips the test when the variable is absent — the local
// default, since not every developer machine has a PostgreSQL reachable.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(testDatabaseURLEnv)
	if url == "" {
		t.Skipf("%s not set; skipping PostgreSQL integration test", testDatabaseURLEnv)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	require.NoError(t, pool.Ping(ctx))
	require.NoError(t, postgres.Migrate(ctx, pool))
	return pool
}

// fixture is one fully-wired chain of parent rows (scenario, campaign,
// campaign_teams, campaign_scenarios) plus one assignment satisfying the
// foreign keys migrations/001_init.sql declares. Every ID is randomized so
// concurrent test runs against a shared, never-truncated database never
// collide.
type fixture struct {
	CampaignID   string
	TeamID       string
	RevisionID   string
	AssignmentID string
}

func randomID(t *testing.T, prefix string) string {
	t.Helper()
	buf := make([]byte, 8)
	_, err := rand.Read(buf)
	require.NoError(t, err)
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(buf))
}

// seedFixture inserts one campaign in campaignState with one committed team
// and scenario, then one assignment referencing them, and returns the IDs a
// test needs to exercise Store against it.
func seedFixture(t *testing.T, ctx context.Context, pool *pgxpool.Pool, campaignState campaign.State, deadline time.Time, withoutMatch ...bool) fixture {
	t.Helper()

	f := fixture{
		CampaignID:   randomID(t, "camp"),
		TeamID:       randomID(t, "team"),
		RevisionID:   randomID(t, "rev"),
		AssignmentID: randomID(t, "asg"),
	}
	topologyName := randomID(t, "cf")

	_, err := pool.Exec(ctx, `
		INSERT INTO scenarios (revision_id, digest, bundle_ref, published_at)
		VALUES ($1, 'digest', 'bundle_ref', now())
	`, f.RevisionID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO campaigns (id, name, state, window_open_at, window_close_at) VALUES ($1, 'test campaign', $2, now(), now() + interval '1 hour')`,
		f.CampaignID, string(campaignState))
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams (campaign_id, team_id, name) VALUES ($1, $2, 'test team')`, f.CampaignID, f.TeamID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios (campaign_id, revision_id, display_name, ordinal) VALUES ($1, $2, 'test scenario', 0)`,
		f.CampaignID, f.RevisionID)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, `
		INSERT INTO assignments (id, campaign_id, team_id, revision_id, topology_name, inputs_digest, ready_deadline_at)
		VALUES ($1, $2, $3, $4, $5, 'inputs-digest', $6)
	`, f.AssignmentID, f.CampaignID, f.TeamID, f.RevisionID, topologyName, deadline)
	require.NoError(t, err)

	var hasMatches bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass('matches') IS NOT NULL`).Scan(&hasMatches))
	if hasMatches && len(withoutMatch) == 0 {
		seedMatch(t, ctx, pool, f.AssignmentID, f.CampaignID, f.TeamID)
	}
	return f
}

func seedMatch(t *testing.T, ctx context.Context, pool *pgxpool.Pool, id, cid, team string) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	matchID := campaign.DeriveOffensiveMatchID(cid, team)
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id) VALUES($1,$2,$3) ON CONFLICT(id) DO NOTHING`, matchID, cid, team)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role)
		SELECT $1,$2,$3,$4,'red' WHERE NOT EXISTS
		(SELECT 1 FROM match_seats WHERE match_id=$2 AND role='red')`, matchID+"-red", matchID, cid, team)
	require.NoError(t, err)
	var revision string
	err = tx.QueryRow(ctx, `SELECT revision_id FROM assignments WHERE id=$1`, id).Scan(&revision)
	require.NoError(t, err)
	var duplicate bool
	require.NoError(t, tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM match_environments WHERE match_id=$1 AND scenario_revision_id=$2)`, matchID, revision).Scan(&duplicate))
	if duplicate {
		// Switch tests often add a second environment to the same red Match.
		revision = randomID(t, "rev")
		_, err = tx.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, revision)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal)
			VALUES($1,$2,'next',(SELECT COALESCE(max(ordinal),-1)+1 FROM campaign_scenarios WHERE campaign_id=$1))`, cid, revision)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `UPDATE assignments SET revision_id=$2 WHERE id=$1`, id, revision)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
		VALUES($1,$2,$3,$4,(SELECT ordinal FROM campaign_scenarios WHERE campaign_id=$2 AND revision_id=$4))`, matchID, cid, id, revision)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
}

// findRecord returns the AssignmentRecord in records whose ID matches id, or
// fails the test — every LoadActive assertion below wants "the row I just
// seeded", not "whatever else happens to share the table".
func findRecord(t *testing.T, records []reconcile.AssignmentRecord, id string) reconcile.AssignmentRecord {
	t.Helper()
	for _, r := range records {
		if r.Assignment.ID == id {
			return r
		}
	}
	t.Fatalf("assignment %s not found in LoadActive result (%d records)", id, len(records))
	return reconcile.AssignmentRecord{}
}

func TestAssignmentRoundTrip(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Millisecond)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)

	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	record := findRecord(t, records, f.AssignmentID)

	require.Equal(t, f.CampaignID, record.Assignment.CampaignID)
	require.Equal(t, f.TeamID, record.Assignment.TeamID)
	require.Equal(t, f.RevisionID, record.Assignment.ScenarioRevisionID)
	require.Equal(t, "inputs-digest", record.Assignment.InputsDigest)
	require.WithinDuration(t, deadline, record.Assignment.ReadyDeadlineAt, time.Second)
	require.Equal(t, 0, record.Assignment.Generation)
	require.Equal(t, int64(1), record.Version)
	require.Equal(t, campaign.StateOpen, record.CampaignState)
	require.Equal(t, 3, record.RebuildBudget)
	require.False(t, record.Assignment.IsTerminal())
}

// TestLoadActiveIncludesTerminalAssignments proves the doc comment on
// AssignmentStore.LoadActive: a terminal assignment in an archived campaign
// must still come back, because it needs one more pass through
// campaign.Decide to trigger cleanup (decideTerminal in
// internal/core/campaign/decide.go). Filtering by outcome is not this
// port's job.
func TestLoadActiveIncludesTerminalAssignments(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute)
	f := seedFixture(t, ctx, pool, campaign.StateArchived, deadline)

	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)

	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	record := findRecord(t, records, f.AssignmentID)

	require.True(t, record.Assignment.IsTerminal())
	require.NotNil(t, record.Assignment.Outcome)
	require.Equal(t, campaign.OutcomeReady, *record.Assignment.Outcome)
	require.Equal(t, campaign.StateArchived, record.CampaignState)
}

// TestLoadActiveStartsRuntimeWorkOnlyForOpenCampaigns mirrors the reconciler
// boundary: draft and committed campaigns have no runtime resources yet and
// must not surface assignments. Archived assignments remain visible so the
// next round can clean them up.
func TestLoadActiveStartsRuntimeWorkOnlyForOpenCampaigns(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute)
	draft := seedFixture(t, ctx, pool, campaign.StateDraft, deadline)
	committed := seedFixture(t, ctx, pool, campaign.StateCommitted, deadline)
	open := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)
	closed := seedFixture(t, ctx, pool, campaign.StateClosed, deadline)
	discarded := seedFixture(t, ctx, pool, campaign.StateDiscarded, deadline)

	records, err := store.LoadActive(ctx)
	require.NoError(t, err)

	var seen []string
	for _, r := range records {
		seen = append(seen, r.Assignment.ID)
	}
	require.NotContains(t, seen, draft.AssignmentID)
	require.NotContains(t, seen, committed.AssignmentID)
	require.Contains(t, seen, open.AssignmentID)
	require.NotContains(t, seen, closed.AssignmentID)
	require.NotContains(t, seen, discarded.AssignmentID)
}

// TestCommitReadyLostCASReturnsOkFalse proves the CAS contract
// AssignmentStore's doc promises: a caller racing against another writer
// gets ok=false, not an error — decision idempotence in practice, per
// docs/concepts/architecture.md 第三节's three properties.
func TestCommitReadyLostCASReturnsOkFalse(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)

	// A first writer commits successfully at the version the row was
	// created with.
	ok, err := store.CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
	require.NoError(t, err)
	require.True(t, ok)

	// A second writer, racing with a now-stale version, must lose cleanly:
	// ok=false, no error, and the outcome it tried to write never lands
	// (this call is CommitFailed, which would have overwritten a ready
	// outcome with a failed one if the CAS did not hold).
	ok, err = store.CommitFailed(ctx, f.AssignmentID, 1, campaign.FailureTimeout, "should never land", failureEvent(t, f.AssignmentID, campaign.FailureTimeout, "should never land"))
	require.NoError(t, err)
	require.False(t, ok)

	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	record := findRecord(t, records, f.AssignmentID)
	require.Equal(t, campaign.OutcomeReady, *record.Assignment.Outcome)
	require.Equal(t, int64(2), record.Version)
}

func TestCommitReadyRejectsArchivedCampaign(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)

	ok, err := postgres.NewAssignmentRepository(pool, 3).CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
	require.NoError(t, err)
	require.False(t, ok, "a stale ready observation must lose after the campaign is archived")
	var outcome *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT outcome FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&outcome))
	require.Nil(t, outcome)
}

func TestCommitReadyRejectsInactiveOrPendingAssignment(t *testing.T) {
	for _, column := range []string{"active", "suspend_pending"} {
		t.Run(column, func(t *testing.T) {
			pool := testPool(t)
			ctx := context.Background()
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			value := "false"
			if column == "suspend_pending" {
				value = "true"
			}
			_, err := pool.Exec(ctx, fmt.Sprintf("UPDATE assignments SET %s=%s WHERE id=$1", column, value), f.AssignmentID)
			require.NoError(t, err)
			ok, err := postgres.NewAssignmentRepository(pool, 3).CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
			require.NoError(t, err)
			require.False(t, ok)
		})
	}
}

func TestReserveSubnetRejectsArchivedAndStaleGeneration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewAssignmentRepository(pool, 3)

	_, err := store.ReserveSubnet(ctx, f.AssignmentID, 1)
	require.Error(t, err, "a caller cannot reserve a future generation")
	_, err = store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.Error(t, err, "archived assignments cannot reserve runtime subnets")
}

// TestCommitRebuildLostCASReturnsOkFalse is CommitRebuild's version of the
// same property: a stale expectedVersion loses without error and without
// advancing the generation.
func TestCommitRebuildLostCASReturnsOkFalse(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, deadline)

	ok, err := store.CommitRebuild(ctx, f.AssignmentID, 1, 1, reconcile.NewRebuildEvent(f.AssignmentID, time.Now(), 1))
	require.NoError(t, err)
	require.True(t, ok)

	ok, err = store.CommitRebuild(ctx, f.AssignmentID, 1, 2, reconcile.NewRebuildEvent(f.AssignmentID, time.Now(), 2))
	require.NoError(t, err)
	require.False(t, ok)

	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	record := findRecord(t, records, f.AssignmentID)
	require.Equal(t, 1, record.Assignment.Generation)
	require.Equal(t, int64(2), record.Version)
	name, err := campaign.DeriveTopologyName(record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, 0)
	require.NoError(t, err)
	op, err := store.FindUnfinished(ctx, name)
	require.NoError(t, err)
	require.NotNil(t, op, "committed rebuild must leave recoverable old-generation cleanup")
	require.Equal(t, reconcile.RuntimeIntentRebuild, op.Intent)
	require.Equal(t, reconcile.RuntimeStatusPending, op.Status)
	require.Equal(t, record.Assignment.IntentRevision, op.IntentRevision)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_runtime_operations WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Equal(t, 1, count, "CAS loser cannot append another cleanup operation")

}

func TestSubnetAllocationsStayUniqueAcrossGenerationsAndRecycleOnArchive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 2)

	first := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	second := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))

	firstG0, err := store.ReserveSubnet(ctx, first.AssignmentID, 0)
	require.NoError(t, err)
	repeated, err := store.ReserveSubnet(ctx, first.AssignmentID, 0)
	require.NoError(t, err)
	require.Equal(t, firstG0, repeated, "a retry must keep the same topology CIDR")

	secondG0, err := store.ReserveSubnet(ctx, second.AssignmentID, 0)
	require.NoError(t, err)
	require.NotEqual(t, firstG0, secondG0, "two live assignments must never share a Docker subnet")

	ok, err := store.CommitRebuild(ctx, first.AssignmentID, 1, 1, reconcile.NewRebuildEvent(first.AssignmentID, time.Now(), 1))
	require.NoError(t, err)
	require.True(t, ok)
	firstG1, err := store.ReserveSubnet(ctx, first.AssignmentID, 1)
	require.NoError(t, err)
	require.NotEqual(t, firstG0, firstG1, "a retained generation needs a distinct subnet")
	require.NotEqual(t, secondG0, firstG1)

	ok, err = store.CommitDestroyed(ctx, first.AssignmentID, 2, reconcile.NewDestroyedEvent(first.AssignmentID, time.Now(), "ready", false))
	require.NoError(t, err)
	require.True(t, ok)

	third := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	thirdG0, err := store.ReserveSubnet(ctx, third.AssignmentID, 0)
	require.NoError(t, err)
	require.Equal(t, firstG0, thirdG0, "archive releases every retained generation slot")
}

func TestCommitResetRearmsTerminalAssignmentWithFreshSubnet(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 2)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))

	g0, err := store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	ok, err := store.CommitReady(ctx, f.AssignmentID, 1, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
	require.NoError(t, err)
	require.True(t, ok)

	resetDeadline := time.Now().Add(45 * time.Minute).UTC()
	ok, err = store.CommitReset(ctx, f.AssignmentID, 2, 1, resetDeadline)
	require.NoError(t, err)
	require.True(t, ok)
	g1, err := store.ReserveSubnet(ctx, f.AssignmentID, 1)
	require.NoError(t, err)
	require.NotEqual(t, g0, g1)

	record := findRecord(t, mustLoadActive(t, ctx, store), f.AssignmentID)
	require.Equal(t, 1, record.Assignment.Generation)
	require.Nil(t, record.Assignment.Outcome)
	require.Empty(t, record.Assignment.FailureClass)
	require.Empty(t, record.Assignment.FailureMessage)
	require.WithinDuration(t, resetDeadline, record.Assignment.ReadyDeadlineAt, time.Second)
}

func TestCommitResetCapsReadyDeadlineAtCampaignClose(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 2)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(-time.Minute))
	windowCloseAt := time.Now().Add(10 * time.Minute).UTC()
	_, err := pool.Exec(ctx, `UPDATE campaigns SET window_close_at = $2 WHERE id = $1`, f.CampaignID, windowCloseAt)
	require.NoError(t, err)

	ok, err := store.CommitReset(ctx, f.AssignmentID, 1, 1, time.Now().Add(30*time.Minute))
	require.NoError(t, err)
	require.True(t, ok)

	record := findRecord(t, mustLoadActive(t, ctx, store), f.AssignmentID)
	require.WithinDuration(t, windowCloseAt, record.Assignment.ReadyDeadlineAt, time.Second)
}

func mustLoadActive(t *testing.T, ctx context.Context, store *postgres.AssignmentRepository) []reconcile.AssignmentRecord {
	t.Helper()
	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	return records
}

// TestAppendPreservesObservedAndConditions round-trips an Event through
// Append, reading the row back directly (EventAppender exposes no read
// method, so the test queries the table it just wrote). It covers both the
// "topology observed, conditions present" case and the "nothing observed at
// all" case NewFailureEvent produces when a deadline fires before any
// topology status ever existed.
func TestAppendPreservesObservedAndConditions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)

	deadline := time.Now().Add(30 * time.Minute)
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, deadline)

	occurredAt := time.Now().UTC().Truncate(time.Millisecond)
	failed, err := reconcile.NewFailureEvent(
		f.AssignmentID, occurredAt, "converging",
		campaign.FailureAssertionFailed, "canary check failed: expected 200, got 500",
		true,
		[]campaign.Condition{{
			Type:         campaign.ConditionAsserted,
			Status:       campaign.ConditionFalse,
			ObservedAt:   occurredAt,
			Reason:       "CheckFailed",
			Message:      "canary check failed: expected 200, got 500",
			FailedChecks: []string{"http-canary"},
		}},
	)
	require.NoError(t, err)
	require.NoError(t, store.Append(ctx, failed))

	row := pool.QueryRow(ctx, `
		SELECT actor, from_phase, to_phase, reason, message, observed, conditions
		FROM assignment_events WHERE assignment_id = $1 AND to_phase = 'failed'
	`, f.AssignmentID)

	var (
		actor, fromPhase, toPhase, reason, message string
		observed                                   bool
		conditionsRaw                              []byte
	)
	require.NoError(t, row.Scan(&actor, &fromPhase, &toPhase, &reason, &message, &observed, &conditionsRaw))

	require.Equal(t, reconcile.ActorReconciler, actor)
	require.Equal(t, "converging", fromPhase)
	require.Equal(t, "failed", toPhase)
	require.Equal(t, string(campaign.FailureAssertionFailed), reason)
	require.Equal(t, "canary check failed: expected 200, got 500", message)
	require.True(t, observed)
	require.NotNil(t, conditionsRaw, "conditions must be present on a failure event")

	var conditions []campaign.Condition
	require.NoError(t, json.Unmarshal(conditionsRaw, &conditions))
	require.Len(t, conditions, 1)
	require.Equal(t, campaign.ConditionAsserted, conditions[0].Type)
	require.Equal(t, campaign.ConditionFalse, conditions[0].Status)
	require.Equal(t, []string{"http-canary"}, conditions[0].FailedChecks)

	// A ready event carries no conditions at all: Observed's absence must
	// come back as SQL NULL, not a fabricated empty array.
	readyID := randomID(t, "asg2")
	_, err = pool.Exec(ctx, `
		INSERT INTO assignments (id, campaign_id, team_id, revision_id, topology_name, inputs_digest, ready_deadline_at)
		VALUES ($1, $2, $3, $4, $5, 'inputs-digest', $6)
	`, readyID, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"), deadline)
	require.NoError(t, err)

	ready := reconcile.NewReadyEvent(readyID, occurredAt, "converging")
	require.NoError(t, store.Append(ctx, ready))

	row = pool.QueryRow(ctx, `SELECT observed, conditions FROM assignment_events WHERE assignment_id = $1 AND to_phase = 'ready'`, readyID)
	var readyObserved bool
	var readyConditions []byte
	require.NoError(t, row.Scan(&readyObserved, &readyConditions))
	require.False(t, readyObserved)
	require.Nil(t, readyConditions)
}

func TestLoadCandidateReturnsOnlyRequestedEligibleAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	got, found, err := store.LoadCandidate(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, f.AssignmentID, got.Assignment.ID)
	require.Equal(t, 3, got.RebuildBudget)
	_, found, err = store.LoadCandidate(ctx, "missing-assignment")
	require.NoError(t, err)
	require.False(t, found)
	_, err = pool.Exec(ctx, "UPDATE campaigns SET state='closed' WHERE id=$1", f.CampaignID)
	require.NoError(t, err)
	_, found, err = store.LoadCandidate(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, found)
}

func TestReadSubnetPreservesHistoricalAllocationAfterReset(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	old, err := store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	a, version, err := store.AssignmentForReset(ctx, f.AssignmentID)
	require.NoError(t, err)
	ok, err := store.CommitReset(ctx, f.AssignmentID, version, a.Generation+1, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.True(t, ok)
	retained, err := store.ReadSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	require.Equal(t, old, retained)
	_, err = store.ReadSubnet(ctx, f.AssignmentID, 99)
	require.Error(t, err)
}

func TestModernResetGuardIncludesSuspensionAndOlderGenerationWork(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 3)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	pending, err := store.HasPendingRuntime(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, pending)
	_, err = pool.Exec(ctx, "UPDATE assignments SET suspend_pending=true WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	pending, err = store.HasPendingRuntime(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, pending)
	_, err = pool.Exec(ctx, "UPDATE assignments SET suspend_pending=false,generation=1 WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	name, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = store.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentDestroy, name, 1)
	require.NoError(t, err)
	pending, err = store.HasPendingRuntime(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, pending, "old generation operation must block reset")
}

// ResolveAbsentRelease is the only path that closes a failed release intent
// without a provider run: it must be CAS-guarded and must never accept an
// operation that admitted an external run.
func TestResolveAbsentReleaseIsCASGuardedAndRefusesAdmittedRuns(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool, 1)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	name := "cf-absent-release-" + f.AssignmentID

	op, err := store.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentArchive, name, 1)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='failed', last_error='state_conflict' WHERE id=$1`, op.ID)
	require.NoError(t, err)

	latest, err := store.FindLatest(ctx, name)
	require.NoError(t, err)
	require.NotNil(t, latest)
	require.Equal(t, reconcile.RuntimeStatusFailed, latest.Status)

	failed, err := store.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, store.ResolveAbsentRelease(ctx, failed))
	resolved, err := store.Load(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusSucceeded, resolved.Status)
	require.Empty(t, resolved.ExternalRef)
	require.ErrorIs(t, store.ResolveAbsentRelease(ctx, failed), reconcile.ErrRuntimeOperationConflict, "a stale version must not resolve twice")

	admitted, err := store.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentDestroy, name+"-admitted", 1)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='failed', external_ref='run-1', last_error='operation_failed' WHERE id=$1`, admitted.ID)
	require.NoError(t, err)
	admitted, err = store.Load(ctx, admitted.ID)
	require.NoError(t, err)
	require.ErrorIs(t, store.ResolveAbsentRelease(ctx, admitted), reconcile.ErrRuntimeOperationConflict)
}
