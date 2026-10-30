package postgres_test

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/migrations"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	matchquery "github.com/pku-asal/cyberfield/internal/app/matches"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

func scenarioChangeVersion(t *testing.T, pool *pgxpool.Pool, cid string) int64 {
	t.Helper()
	var v int64
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT version FROM campaigns WHERE id=$1`, cid).Scan(&v))
	return v
}
func scenarioChangeCampaign(t *testing.T, mode campaign.Mode) (*pgxpool.Pool, *buildcampaign.UseCase, string, []string, []string, []byte) {
	t.Helper()
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewCampaignRepository(pool)
	catalog := postgres.NewScenarioStore(pool)
	key := []byte("scenario-change-test-master-key")
	revisions := []string{randomID(t, "rev"), randomID(t, "rev")}
	for _, rev := range revisions {
		seedScenario(t, ctx, pool, rev)
		_, err := pool.Exec(ctx, `UPDATE scenarios SET canary_variable='[{"name":"flag","value":100}]' WHERE revision_id=$1`, rev)
		require.NoError(t, err)
	}
	usecase := buildcampaign.New(catalog, store)
	cid := randomID(t, "camp")
	_, err := usecase.Build(ctx, key, buildcampaign.Input{CampaignID: cid, Name: "live", Mode: mode, Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revisions[0]}}, WindowOpenAt: time.Now().Add(-time.Hour), WindowCloseAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	teams := []string{randomID(t, "red"), randomID(t, "red"), randomID(t, "blue")}
	for _, team := range teams {
		_, err = usecase.AddTeam(ctx, key, buildcampaign.AddTeamInput{CampaignID: cid, TeamID: team})
		require.NoError(t, err)
	}
	matches := []string{}
	if mode == campaign.ModeAdversarial {
		for _, red := range teams[:2] {
			r, e := usecase.CreatePairing(ctx, key, buildcampaign.PairingInput{CampaignID: cid, RedTeamID: red, BlueTeamID: teams[2]})
			require.NoError(t, e)
			matches = append(matches, r.MatchID)
		}
	} else {
		for _, red := range teams[:2] {
			matches = append(matches, campaign.DeriveOffensiveMatchID(cid, red))
		}
	}
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='open' WHERE id=$1`, cid)
	require.NoError(t, err)
	return pool, usecase, cid, revisions, matches, key
}

func TestScenarioImportTargetsAndFutureEnrollment(t *testing.T) {
	for _, mode := range []campaign.Mode{campaign.ModeOffensive, campaign.ModeAdversarial} {
		t.Run(string(mode), func(t *testing.T) {
			pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, mode)
			ctx := t.Context()
			in := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "selected", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1], DisplayName: "added"}}, MatchIDs: matches[:1]}
			out, err := u.ImportScenarios(ctx, key, in)
			require.NoError(t, err)
			require.Len(t, out.AssignmentIDs, 1)
			a, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, out.AssignmentIDs[0])
			require.NoError(t, err)
			require.False(t, a.Assignment.Active)
			require.NotEmpty(t, a.Assignment.RuntimeIdentity)
			replay, err := u.ImportScenarios(ctx, key, in)
			require.NoError(t, err)
			require.Equal(t, out, replay)
			changed := in
			changed.Policy = "fresh"
			_, err = u.ImportScenarios(ctx, key, changed)
			require.ErrorIs(t, err, buildcampaign.ErrScenariosFrozen)
			in.ExpectedVersion = out.Version
			in.IdempotencyKey = "skipped"
			in.MatchIDs = matches[1:]
			out, err = u.ImportScenarios(ctx, key, in)
			require.NoError(t, err)
			require.Len(t, out.AssignmentIDs, 1)
			_, err = u.AddTeam(ctx, key, buildcampaign.AddTeamInput{CampaignID: cid, TeamID: randomID(t, "later")})
			require.NoError(t, err)
			if mode == campaign.ModeOffensive {
				var n int
				require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND revision_id=$2 AND retired_at IS NULL`, cid, revs[1]).Scan(&n))
				require.Equal(t, 3, n)
			}
		})
	}
}
func TestScenarioRemovalGuardsAndAtomicRollback(t *testing.T) {
	pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
	ctx := t.Context()
	imp, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "import", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches})
	require.NoError(t, err)
	id := imp.AssignmentIDs[0]
	in := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: imp.Version, IdempotencyKey: "remove", RevisionID: revs[1], Policy: "hide"}
	for _, set := range []string{"active=true", "active=false,suspend_pending=true"} {
		_, err = pool.Exec(ctx, `UPDATE assignments SET `+set+` WHERE id=$1`, id)
		require.NoError(t, err)
		_, err = u.RetireScenario(ctx, in)
		var conflict *buildcampaign.ScenarioConflict
		require.ErrorAs(t, err, &conflict)
		require.Len(t, conflict.Blockers, 1)
		require.Equal(t, in.ExpectedVersion, scenarioChangeVersion(t, pool, cid))
	}
	_, err = pool.Exec(ctx, `UPDATE assignments SET active=false,suspend_pending=false WHERE id=$1`, id)
	require.NoError(t, err)
	// A failing lifecycle event must roll back retirement, visibility and roster.
	installFailingEventTrigger(t, pool, id)
	_, err = u.RetireScenario(ctx, in)
	require.Error(t, err)
	var retired bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT retired_at IS NOT NULL FROM assignments WHERE id=$1`, id).Scan(&retired))
	require.False(t, retired)
	_, err = pool.Exec(ctx, `DROP TRIGGER scenario_fail_event ON assignment_events`)
	require.NoError(t, err)
	out, err := u.RetireScenario(ctx, in)
	require.NoError(t, err)
	require.Len(t, out.AssignmentIDs, 2)
	replay, err := u.RetireScenario(ctx, in)
	require.NoError(t, err)
	require.Equal(t, out, replay)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignment(ctx, cid, aTeam(t, pool, id), id)
	require.Error(t, err)
	// Cleanup must finish before exact-revision re-import.
	_, err = u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: out.Version, IdempotencyKey: "too-early", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches})
	require.ErrorIs(t, err, buildcampaign.ErrScenariosFrozen)
}
func aTeam(t *testing.T, pool *pgxpool.Pool, id string) string {
	t.Helper()
	var team string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT team_id FROM assignments WHERE id=$1`, id).Scan(&team))
	return team
}
func installFailingEventTrigger(t *testing.T, pool *pgxpool.Pool, id string) {
	t.Helper()
	_, err := pool.Exec(t.Context(), fmt.Sprintf(`CREATE OR REPLACE FUNCTION scenario_fail_event_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.assignment_id='%s' AND NEW.reason='scenario_retired' THEN RAISE EXCEPTION 'test event failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER scenario_fail_event BEFORE INSERT ON assignment_events FOR EACH ROW EXECUTE FUNCTION scenario_fail_event_fn()`, id))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS scenario_fail_event ON assignment_events; DROP FUNCTION IF EXISTS scenario_fail_event_fn()`)
	})
}
func TestScenarioReimportProgressAndScores(t *testing.T) {
	for _, policy := range []string{"restore", "fresh"} {
		t.Run(policy, func(t *testing.T) {
			pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
			ctx := t.Context()
			repo := postgres.NewAssignmentRepository(pool)
			out, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "import", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches[:1]})
			require.NoError(t, err)
			id := out.AssignmentIDs[0]
			team := aTeam(t, pool, id)
			p := identity.Principal{Kind: identity.Team, SubjectID: team, CampaignID: cid, TeamID: team}
			scores := postgres.NewScoringStore(pool)
			result, err := scores.Submit(ctx, key, p, id, string(canary.DeriveValue(key, id, 0, "flag")))
			require.NoError(t, err)
			require.Equal(t, "correct", result.Status)
			retired, err := u.RetireScenario(ctx, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: out.Version, IdempotencyKey: "retire", RevisionID: revs[1], Policy: "hide"})
			require.NoError(t, err)
			assertMatchRetirement(t, cid, postgres.NewCampaignRepository(pool), map[string]bool{id: true})
			assertMatchRetirement(t, cid, repo, map[string]bool{id: true})
			// Global removal retains scored environments and events,
			// even while their durable resource cleanup is still pending.
			catalog := postgres.NewScenarioStore(pool)
			revision, flags, err := catalog.GetScenario(ctx, revs[1])
			require.NoError(t, err)
			require.NoError(t, catalog.DeleteScenarios(ctx, []string{revs[1]}))
			var awards, events int
			require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM score_awards WHERE assignment_id=$1`, id).Scan(&awards))
			require.Equal(t, 1, awards)
			require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_events WHERE assignment_id=$1 AND reason='scenario_retired'`, id).Scan(&events))
			require.Equal(t, 1, events)
			_, _, err = catalog.GetScenario(ctx, revs[1])
			require.ErrorIs(t, err, scenario.ErrNotFound)
			assertMatchRetirement(t, cid, repo, map[string]bool{id: true})
			require.NoError(t, catalog.SaveScenario(ctx, revision, flags))
			totals, err := scores.TeamScores(ctx, cid)
			require.NoError(t, err)
			require.Zero(t, totals[team])
			a, err := repo.GetAssignment(ctx, id)
			require.NoError(t, err)
			// This fixture never submitted external work. Confirm its empty cleanup.
			ok, err := repo.CommitDestroyed(ctx, id, a.Version, reconcile.Event{AssignmentID: id, OccurredAt: time.Now(), Actor: "test", FromPhase: "retired", ToPhase: "gone", Reason: "cleanup"})
			require.NoError(t, err)
			require.True(t, ok)
			imported, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: retired.Version, IdempotencyKey: "reimport", Policy: policy, Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches[:1]})
			require.NoError(t, err)
			require.Len(t, imported.AssignmentIDs, 1)
			next := imported.AssignmentIDs[0]
			require.NotEqual(t, id, next)
			assertMatchRetirement(t, cid, postgres.NewCampaignRepository(pool), map[string]bool{id: true, next: false})
			assertMatchRetirement(t, cid, repo, map[string]bool{id: true, next: false})
			old, err := repo.GetAssignment(ctx, id)
			require.NoError(t, err)
			current, err := repo.GetAssignment(ctx, next)
			require.NoError(t, err)
			oldName, _ := old.Assignment.TopologyForGeneration(0)
			newName, _ := current.Assignment.TopologyForGeneration(0)
			require.NotEqual(t, oldName, newName)
			progress, err := scores.Progress(ctx, p, next)
			require.NoError(t, err)
			if policy == "restore" {
				require.Equal(t, 1, progress.Solved)
			} else {
				require.Zero(t, progress.Solved)
			}
			stale, staleErr := scores.Submit(ctx, key, p, next, string(canary.DeriveValue(key, id, 0, "flag")))
			require.NoError(t, staleErr)
			require.Equal(t, "incorrect", stale.Status, "old assignment flag must not authenticate the replacement")
			result, err = scores.Submit(ctx, key, p, next, string(canary.DeriveValue(key, next, 0, "flag")))
			require.NoError(t, err)
			if policy == "restore" {
				require.Equal(t, "already_solved", result.Status)
			} else {
				require.Equal(t, "correct", result.Status)
			}
			totals, err = scores.TeamScores(ctx, cid)
			require.NoError(t, err)
			require.Equal(t, 100, totals[team])
			if policy == "restore" {
				_, err = u.RetireScenario(ctx, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: imported.Version, IdempotencyKey: "retire-again", RevisionID: revs[1], Policy: "hide"})
				require.NoError(t, err)
				totals, err = scores.TeamScores(ctx, cid)
				require.NoError(t, err)
				require.Zero(t, totals[team], "inherited awards must also be excluded")
			}
		})
	}
}

func assertMatchRetirement(t *testing.T, campaignID string, reader matchquery.Reader, expected map[string]bool) {
	t.Helper()
	groups, err := reader.ListMatches(t.Context(), campaignID)
	require.NoError(t, err)
	actual := make(map[string]bool)
	for _, group := range groups {
		for _, environment := range group.Environments {
			actual[environment.AssignmentID] = environment.Retired
		}
	}
	for id, retired := range expected {
		require.Contains(t, actual, id, "%T must retain membership history", reader)
		require.Equal(t, retired, actual[id], "%T returned the wrong retirement status for %s", reader, id)
	}
}

func TestScenarioRemovalRejectsExecutingResetAndCancelsApproval(t *testing.T) {
	pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
	ctx := t.Context()
	imp, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "import", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches[:1]})
	require.NoError(t, err)
	id := imp.AssignmentIDs[0]
	requestID := randomID(t, "reset")
	_, err = pool.Exec(ctx, `INSERT INTO reset_requests(id,assignment_id,idempotency_key,requester_kind,requester_subject,status,old_generation) VALUES($1,$2,'test','team','test','pending',0)`, requestID, id)
	require.NoError(t, err)
	in := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: imp.Version, IdempotencyKey: "retire", RevisionID: revs[1], Policy: "keep"}
	_, err = u.RetireScenario(ctx, in)
	require.ErrorIs(t, err, buildcampaign.ErrScenariosFrozen)
	_, err = pool.Exec(ctx, `UPDATE reset_requests SET status='awaiting_approval' WHERE id=$1`, requestID)
	require.NoError(t, err)
	_, err = u.RetireScenario(ctx, in)
	require.NoError(t, err)
	var status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM reset_requests WHERE id=$1`, requestID).Scan(&status))
	require.Equal(t, "rejected", status)
}
func TestScenarioRemovalSerializesWithActivation(t *testing.T) {
	pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
	ctx := t.Context()
	imp, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "import", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches[:1]})
	require.NoError(t, err)
	id := imp.AssignmentIDs[0]
	team := aTeam(t, pool, id)
	gate := make(chan struct{})
	activation := make(chan error, 1)
	removal := make(chan error, 1)
	go func() {
		<-gate
		_, err := postgres.NewAssignmentRepository(pool).ActivateAssignment(ctx, cid, team, id)
		activation <- err
	}()
	go func() {
		<-gate
		_, err := u.RetireScenario(ctx, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: imp.Version, IdempotencyKey: "retire", RevisionID: revs[1], Policy: "keep"})
		removal <- err
	}()
	close(gate)
	activateErr, removeErr := <-activation, <-removal
	require.NotEqual(t, activateErr == nil, removeErr == nil)
	if activateErr == nil {
		require.ErrorIs(t, removeErr, buildcampaign.ErrScenariosFrozen)
	}
	var active, retired bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active,retired_at IS NOT NULL FROM assignments WHERE id=$1`, id).Scan(&active, &retired))
	require.False(t, active && retired)
}
func TestRetiredEnvironmentCleanupRecoversInClosedCampaign(t *testing.T) {
	pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
	ctx := t.Context()
	imp, err := u.ImportScenarios(ctx, key, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "import", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches[:1]})
	require.NoError(t, err)
	_, err = u.RetireScenario(ctx, buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: imp.Version, IdempotencyKey: "retire", RevisionID: revs[1], Policy: "keep"})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='closed' WHERE id=$1`, cid)
	require.NoError(t, err)
	runtime := &resetRuntime{ready: map[string]bool{}}
	id := imp.AssignmentIDs[0]
	for step := 0; step < 20; step++ {
		store := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
		record, found, err := store.LoadCandidate(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, campaign.StateClosed, record.CampaignState)
		loop := reconcile.NewLoop(resetOneStore{store, id}, runtime, reconcile.ClockFunc(time.Now), key).CoordinateResources(coordination.NewResources()).WithWorkers(2).WithRuntimeOperations(store, runtime, runtime).WithApplyOperations(store, runtime)
		_, err = loop.RunRound(ctx)
		require.NoError(t, err)
		var complete bool
		require.NoError(t, pool.QueryRow(ctx, `SELECT state='complete' FROM assignment_cleanup WHERE assignment_id=$1`, id).Scan(&complete))
		if complete {
			row, err := store.GetAssignment(ctx, id)
			require.NoError(t, err)
			require.Equal(t, "scenario removed before assignment completed", row.Assignment.FailureMessage)
			return
		}
	}
	t.Fatal("retired cleanup did not converge")
}

// Run the new migration over pre-existing rows in a transaction-local schema.
// Rollback removes the schema; published migration bookkeeping is untouched.
func TestScenarioMigrationBackfillsExistingProgressAndMembership(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	schema := "scenario_upgrade_" + strings.ReplaceAll(randomID(t, "test"), "-", "")
	_, err = tx.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `SET LOCAL search_path TO `+pgx.Identifier{schema}.Sanitize())
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `
 CREATE TABLE campaigns(id text PRIMARY KEY);
 CREATE TABLE campaign_scenarios(campaign_id text,revision_id text,PRIMARY KEY(campaign_id,revision_id));
 CREATE TABLE assignments(id text PRIMARY KEY);
 CREATE TABLE match_environments(match_id text,assignment_id text,scenario_revision_id text,PRIMARY KEY(match_id,assignment_id),CONSTRAINT match_environments_scenario_unique UNIQUE(match_id,scenario_revision_id));
 CREATE TABLE score_awards(assignment_id text,scoring_key text,awarded_score int);
 INSERT INTO campaigns VALUES('c');
 INSERT INTO campaign_scenarios VALUES('c','r');
 INSERT INTO assignments VALUES('a');
 INSERT INTO match_environments VALUES('m','a','r');
 INSERT INTO score_awards VALUES('a','a:flag',100);`)
	require.NoError(t, err)
	sql, err := migrations.FS.ReadFile("025_campaign_scenario_changes.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(sql))
	require.NoError(t, err)
	var root, runtime string
	var visible, included, retired bool
	require.NoError(t, tx.QueryRow(ctx, `SELECT progress_root,runtime_identity,history_visible,score_included,retired_at IS NOT NULL FROM assignments WHERE id='a'`).Scan(&root, &runtime, &visible, &included, &retired))
	require.Equal(t, "a", root)
	require.Empty(t, runtime)
	require.True(t, visible)
	require.True(t, included)
	require.False(t, retired)
	var assignment, objective string
	require.NoError(t, tx.QueryRow(ctx, `SELECT assignment_id FROM match_current_environments WHERE match_id='m' AND scenario_revision_id='r'`).Scan(&assignment))
	require.Equal(t, "a", assignment)
	require.NoError(t, tx.QueryRow(ctx, `SELECT progress_root,objective_key FROM score_awards`).Scan(&root, &objective))
	require.Equal(t, "a", root)
	require.Equal(t, "flag", objective)
	var score int
	require.NoError(t, tx.QueryRow(ctx, `SELECT sum(awarded_score) FROM included_score_awards`).Scan(&score))
	require.Equal(t, 100, score)
}

// These tests intentionally use separate transactions (no in-process coordinator)
// to verify the campaign row lock and persisted idempotency boundary themselves.
func TestScenarioConcurrentImportsVersionAndReplay(t *testing.T) {
	for _, sameKey := range []bool{true, false} {
		t.Run(fmt.Sprint("same-key=", sameKey), func(t *testing.T) {
			pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
			input := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "race-a", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches}
			other := input
			if !sameKey {
				other.IdempotencyKey = "race-b"
			}
			type result struct {
				out buildcampaign.ScenarioChangeResult
				err error
			}
			results := make(chan result, 2)
			start := make(chan struct{})
			for _, in := range []buildcampaign.ScenarioChange{input, other} {
				go func(in buildcampaign.ScenarioChange) {
					<-start
					out, err := u.ImportScenarios(t.Context(), key, in)
					results <- result{out, err}
				}(in)
			}
			close(start)
			a, b := <-results, <-results
			if sameKey {
				require.NoError(t, a.err)
				require.NoError(t, b.err)
				require.Equal(t, a.out, b.out)
			} else {
				require.NotEqual(t, a.err == nil, b.err == nil)
				if a.err != nil {
					require.ErrorIs(t, a.err, buildcampaign.ErrScenariosFrozen)
				}
				if b.err != nil {
					require.ErrorIs(t, b.err, buildcampaign.ErrScenariosFrozen)
				}
			}
			require.Equal(t, input.ExpectedVersion+1, scenarioChangeVersion(t, pool, cid))
			var assignments, operations, events int
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND revision_id=$2`, cid, revs[1]).Scan(&assignments))
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM campaign_scenario_operations WHERE campaign_id=$1`, cid).Scan(&operations))
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM assignment_events e JOIN assignments a ON a.id=e.assignment_id WHERE a.campaign_id=$1 AND e.reason='scenario_imported'`, cid).Scan(&events))
			require.Equal(t, len(matches), assignments)
			require.Equal(t, 1, operations)
			require.Equal(t, len(matches), events)
		})
	}
}

func TestScenarioRosterOnlyThenOverlappingTargets(t *testing.T) {
	for _, mode := range []campaign.Mode{campaign.ModeOffensive, campaign.ModeAdversarial} {
		t.Run(string(mode), func(t *testing.T) {
			pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, mode)
			in := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "roster-only", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}}
			out, err := u.ImportScenarios(t.Context(), key, in)
			require.NoError(t, err)
			require.Empty(t, out.AssignmentIDs)
			var n int
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND revision_id=$2`, cid, revs[1]).Scan(&n))
			require.Zero(t, n)
			in.ExpectedVersion = out.Version
			in.IdempotencyKey = "first"
			in.MatchIDs = matches[:1]
			out, err = u.ImportScenarios(t.Context(), key, in)
			require.NoError(t, err)
			require.Len(t, out.AssignmentIDs, 1)
			first := out.AssignmentIDs[0]
			in.ExpectedVersion = out.Version
			in.IdempotencyKey = "overlap"
			in.MatchIDs = matches
			out, err = u.ImportScenarios(t.Context(), key, in)
			require.NoError(t, err)
			require.Len(t, out.AssignmentIDs, 1)
			require.NotEqual(t, first, out.AssignmentIDs[0])
			require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND revision_id=$2`, cid, revs[1]).Scan(&n))
			require.Equal(t, 2, n)
		})
	}
}

func TestScenarioImportEventFailureRollsBackAndRetries(t *testing.T) {
	pool, u, cid, revs, matches, key := scenarioChangeCampaign(t, campaign.ModeOffensive)
	ctx := t.Context()
	in := buildcampaign.ScenarioChange{CampaignID: cid, ExpectedVersion: scenarioChangeVersion(t, pool, cid), IdempotencyKey: "event-failure", Policy: "restore", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: revs[1]}}, MatchIDs: matches}
	// Reject only this campaign's import; cleanup runs before testPool closes.
	_, err := pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION scenario_import_fail_fn() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.reason='scenario_imported' AND EXISTS(SELECT 1 FROM assignments WHERE id=NEW.assignment_id AND campaign_id='%s') THEN RAISE EXCEPTION 'test event failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER scenario_import_fail BEFORE INSERT ON assignment_events FOR EACH ROW EXECUTE FUNCTION scenario_import_fail_fn()`, cid))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS scenario_import_fail ON assignment_events; DROP FUNCTION IF EXISTS scenario_import_fail_fn()`)
	})
	_, err = u.ImportScenarios(ctx, key, in)
	require.Error(t, err)
	require.Equal(t, in.ExpectedVersion, scenarioChangeVersion(t, pool, cid))
	for _, query := range []string{
		`SELECT count(*) FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`,
		`SELECT count(*) FROM assignments WHERE campaign_id=$1 AND revision_id=$2`,
		`SELECT count(*) FROM match_environments WHERE campaign_id=$1 AND scenario_revision_id=$2`,
	} {
		var count int
		require.NoError(t, pool.QueryRow(ctx, query, cid, revs[1]).Scan(&count))
		require.Zero(t, count)
	}
	var operations int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_scenario_operations WHERE campaign_id=$1`, cid).Scan(&operations))
	require.Zero(t, operations)
	_, err = pool.Exec(ctx, `DROP TRIGGER scenario_import_fail ON assignment_events`)
	require.NoError(t, err)
	out, err := u.ImportScenarios(ctx, key, in)
	require.NoError(t, err)
	require.Len(t, out.AssignmentIDs, len(matches))
	replay, err := u.ImportScenarios(ctx, key, in)
	require.NoError(t, err)
	require.Equal(t, out, replay)
}
