package postgres_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/httpapi"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	bscore "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func basisPoints(value int) *int { return &value }

func TestBScoreReplacementAndRewardRefresh(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b admin','admin','approved') RETURNING id`).Scan(&uid))
	admin := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	store := postgres.NewBScoreStore(pool)
	publisher := "evaluator-" + f.CampaignID
	require.NoError(t, store.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: publisher, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	var event int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':flag','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&event))
	_, err := pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':flag','flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, event, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	svc := credentials.New(postgres.NewSecurityStore(pool))
	_, raw, err := svc.Issue(ctx, admin, credentials.Token{Name: "evaluator", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: publisher, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	principal, err := svc.Authenticate(ctx, raw)
	require.NoError(t, err)
	row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	cmd := bscore.Command{RequestID: "r1", AssignmentID: f.AssignmentID, RevisionID: row.Assignment.ScenarioRevisionID, Generation: row.Assignment.Generation, Version: 1, BPS: basisPoints(500)}
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	cmd.RequestID = "r2"
	cmd.Version = 2
	cmd.BPS = basisPoints(700)
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 20))
	snap, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Len(t, snap.Targets, 1)
	require.EqualValues(t, 93, snap.Standings[0].Score)
	_, err = pool.Exec(ctx, `UPDATE bscore_targets SET awards=(SELECT jsonb_agg(a - 'applied_basis_points' - 'deduction_source') FROM jsonb_array_elements(awards) a) WHERE campaign_id=$1`, f.CampaignID)
	require.NoError(t, err)
	legacySnapshot, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Equal(t, 700, legacySnapshot.Targets[0].Awards[0].AppliedBPS)
	require.Equal(t, "environment", legacySnapshot.Targets[0].Awards[0].DeductionSource)

	cmd.RequestID = "old"
	cmd.Version = 1
	_, err = store.Accept(ctx, principal, cmd)
	require.ErrorIs(t, err, bscore.ErrConflict)
	cmd.RequestID = "r3"
	cmd.Version = 3
	cmd.BPS = basisPoints(0)
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 20))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.EqualValues(t, 100, snap.Standings[0].Score)
	_, err = pool.Exec(ctx, `UPDATE assignments SET generation=generation+1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 100))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Equal(t, row.Assignment.Generation+1, snap.Targets[0].Generation)

	// An objective command overrides the environment default for only that
	// objective; the existing flag remains at the environment's 0% ratio.
	_, err = pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100},{"name":"second","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var secondEvent int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':second','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&secondEvent))
	_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':second','flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, secondEvent, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	cmd.RequestID = "objective"
	cmd.Generation = row.Assignment.Generation + 1
	cmd.Version = 1
	cmd.ObjectiveKey = "second"
	cmd.BPS = basisPoints(2000)
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 100))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.EqualValues(t, 180, snap.Standings[0].Score)
	require.Len(t, snap.Targets[0].Adjustments, 1)
	require.Equal(t, "second", snap.Targets[0].Adjustments[0].ObjectiveKey)
	require.Equal(t, 2000, snap.Targets[0].Adjustments[0].AppliedBPS)
	// Simulate the derived JSON shape persisted by 035, without changing inputs.
	_, err = pool.Exec(ctx, `UPDATE bscore_targets SET awards=(SELECT jsonb_agg(a - 'applied_basis_points' - 'deduction_source') FROM jsonb_array_elements(awards) a) WHERE campaign_id=$1`, f.CampaignID)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 100))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	for _, award := range snap.Targets[0].Awards {
		require.Contains(t, []string{"environment", "objective"}, award.DeductionSource)
	}

	var original int
	require.NoError(t, pool.QueryRow(ctx, `SELECT awarded_score FROM score_awards WHERE event_id=$1`, event).Scan(&original))
	require.Equal(t, 100, original)
}

func TestBScoreObjectiveUpdateThroughHTTP(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"first","value":100},{"name":"second","value":100},{"name":"third","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var adminID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b e2e admin','admin','approved') RETURNING id`).Scan(&adminID))
	admin := identity.Principal{Kind: identity.User, SubjectID: adminID, Role: "admin"}
	store := postgres.NewBScoreStore(pool)
	publisher := "evaluator-" + f.CampaignID
	require.NoError(t, store.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: publisher, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	for _, objective := range []string{"first", "second"} {
		var eventID int64
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':'||$3,'flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID, objective).Scan(&eventID))
		_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':'||$5,'flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, eventID, f.CampaignID, f.AssignmentID, f.TeamID, objective)
		require.NoError(t, err)
	}
	credentialService := credentials.New(postgres.NewSecurityStore(pool))
	issued, raw, err := credentialService.Issue(ctx, admin, credentials.Token{Name: "evaluator", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: publisher, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	assignment, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	api := httptest.NewServer(httpapi.New(httpapi.Dependencies{BScore: store, Credentials: credentialService}))
	t.Cleanup(api.Close)
	runnerCtx, stopRunner := context.WithCancel(ctx)
	runnerDone := make(chan struct{})
	go func() { defer close(runnerDone); bscore.Run(runnerCtx, store, nil) }()
	t.Cleanup(func() { stopRunner(); <-runnerDone })
	waitScore := func(expected int64) {
		require.Eventually(t, func() bool {
			req, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, api.URL+"/v1/campaigns/"+f.CampaignID+"/b-score/snapshot", nil)
			if requestErr != nil {
				return false
			}
			req.Header.Set("Authorization", "Bearer "+raw)
			resp, requestErr := api.Client().Do(req)
			if requestErr != nil {
				return false
			}
			defer resp.Body.Close()
			var snap bscore.Snapshot
			return resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&snap) == nil && len(snap.Standings) == 1 && snap.Standings[0].Score == expected && len(snap.Targets) == 1 && snap.Targets[0].Status == "current"
		}, 30*time.Second, 50*time.Millisecond)
	}
	post := func(body string) *http.Response {
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+"/v1/scoring-adjustments", bytes.NewBufferString(body))
		require.NoError(t, requestErr)
		req.Header.Set("Authorization", "Bearer "+raw)
		req.Header.Set("Content-Type", "application/json")
		resp, requestErr := api.Client().Do(req)
		require.NoError(t, requestErr)
		return resp
	}
	base := fmt.Sprintf(`"assignment_id":%q,"scenario_revision_id":%q,"generation":%d`, f.AssignmentID, assignment.Assignment.ScenarioRevisionID, assignment.Assignment.Generation)
	missing := post(`{"request_id":"missing-bps",` + base + `,"objective_key":"first","version":1}`)
	require.NoError(t, missing.Body.Close())
	require.Equal(t, http.StatusBadRequest, missing.StatusCode)
	unknown := post(`{"request_id":"unknown-objective",` + base + `,"objective_key":"not-in-this-scenario","version":1,"deduction_basis_points":2000}`)
	require.NoError(t, unknown.Body.Close())
	require.Equal(t, http.StatusBadRequest, unknown.StatusCode)
	invalidDefault := post(`{"request_id":"invalid-default",` + base + `,"objective_key":"first","version":1,"deduction_basis_points":100,"use_environment_default":true}`)
	require.NoError(t, invalidDefault.Body.Close())
	require.Equal(t, http.StatusBadRequest, invalidDefault.StatusCode)
	defaultRequest := post(`{"request_id":"environment",` + base + `,"version":1,"deduction_basis_points":1000}`)
	require.NoError(t, defaultRequest.Body.Close())
	require.Equal(t, http.StatusAccepted, defaultRequest.StatusCode)
	objectiveRequest := post(`{"request_id":"objective",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2000}`)
	require.NoError(t, objectiveRequest.Body.Close())
	require.Equal(t, http.StatusAccepted, objectiveRequest.StatusCode)
	replay := post(`{"request_id":"objective",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2000}`)
	require.NoError(t, replay.Body.Close())
	require.Equal(t, http.StatusAccepted, replay.StatusCode)
	conflict := post(`{"request_id":"objective",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2500}`)
	require.NoError(t, conflict.Body.Close())
	require.Equal(t, http.StatusConflict, conflict.StatusCode)
	stale := post(`{"request_id":"objective-stale",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2500}`)
	require.NoError(t, stale.Body.Close())
	require.Equal(t, http.StatusConflict, stale.StatusCode)
	waitScore(170)
	get := func() *http.Response {
		req, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, api.URL+"/v1/campaigns/"+f.CampaignID+"/b-score/snapshot", nil)
		require.NoError(t, requestErr)
		req.Header.Set("Authorization", "Bearer "+raw)
		resp, requestErr := api.Client().Do(req)
		require.NoError(t, requestErr)
		return resp
	}
	resp := get()
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var snapshot bscore.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&snapshot))
	require.Len(t, snapshot.Standings, 1)
	require.EqualValues(t, 170, snapshot.Standings[0].Score)
	require.Len(t, snapshot.Targets, 1)
	require.Len(t, snapshot.Targets[0].Awards, 2)
	for _, award := range snapshot.Targets[0].Awards {
		if award.Objective == "first" {
			require.Equal(t, 1000, award.AppliedBPS)
			require.Equal(t, "environment", award.DeductionSource)
		}
		if award.Objective == "second" {
			require.Equal(t, 2000, award.AppliedBPS)
			require.Equal(t, "objective", award.DeductionSource)
		}
	}
	participantSnapshot, err := store.Snapshot(ctx, identity.Principal{Kind: identity.Team, CampaignID: f.CampaignID, TeamID: f.TeamID}, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Empty(t, participantSnapshot.Targets[0].Adjustments)
	for _, award := range participantSnapshot.Targets[0].Awards {
		require.NotContains(t, []string{"first", "second"}, award.Objective)
	}
	beforeUpdate, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	resetDefault := post(`{"request_id":"objective-default",` + base + `,"objective_key":"second","version":2,"deduction_basis_points":0,"use_environment_default":true}`)
	require.NoError(t, resetDefault.Body.Close())
	require.Equal(t, http.StatusAccepted, resetDefault.StatusCode)
	pendingSnapshot, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Contains(t, []string{"pending", "current"}, pendingSnapshot.Targets[0].Status)

	waitScore(180)
	resp = get()
	defer resp.Body.Close()
	var restored bscore.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&restored))
	require.EqualValues(t, 180, restored.Standings[0].Score)
	require.True(t, restored.Targets[0].CalculatedAt.After(*beforeUpdate.Targets[0].CalculatedAt))

	require.True(t, restored.Targets[0].Adjustments[0].UseEnvironmentDefault)
	require.Equal(t, 1000, restored.Targets[0].Adjustments[0].AppliedBPS)
	_, err = pool.Exec(ctx, `UPDATE assignments SET generation=generation+1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	current, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	afterReset := post(fmt.Sprintf(`{"request_id":"objective-after-reset",%s,"objective_key":"second","version":3,"deduction_basis_points":3000}`, fmt.Sprintf(`"assignment_id":%q,"scenario_revision_id":%q,"generation":%d`, f.AssignmentID, current.Assignment.ScenarioRevisionID, current.Assignment.Generation)))
	require.NoError(t, afterReset.Body.Close())
	require.Equal(t, http.StatusAccepted, afterReset.StatusCode)
	waitScore(160)
	zeroOverride := post(fmt.Sprintf(`{"request_id":"objective-zero",%s,"objective_key":"second","version":4,"deduction_basis_points":0}`, fmt.Sprintf(`"assignment_id":%q,"scenario_revision_id":%q,"generation":%d`, f.AssignmentID, current.Assignment.ScenarioRevisionID, current.Assignment.Generation)))
	require.NoError(t, zeroOverride.Body.Close())
	require.Equal(t, http.StatusAccepted, zeroOverride.StatusCode)
	waitScore(190)
	resp = get()
	defer resp.Body.Close()
	var resetSnapshot bscore.Snapshot
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&resetSnapshot))
	require.EqualValues(t, 190, resetSnapshot.Standings[0].Score)
	require.Equal(t, 4, int(resetSnapshot.Targets[0].Adjustments[0].Accepted))
	require.Equal(t, 0, resetSnapshot.Targets[0].Adjustments[0].AppliedBPS)
	// The same publisher in another campaign must not retrieve this receipt.
	other := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	require.NoError(t, store.Configure(ctx, admin, other.CampaignID, bscore.Config{Publisher: publisher, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	_, otherRaw, err := credentialService.Issue(ctx, admin, credentials.Token{Name: "other", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: publisher, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: other.CampaignID}}})
	require.NoError(t, err)
	originalRaw := raw
	raw = otherRaw
	denied := post(`{"request_id":"objective",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2000}`)
	require.NoError(t, denied.Body.Close())
	require.Equal(t, http.StatusForbidden, denied.StatusCode)
	raw = originalRaw
	require.NoError(t, credentialService.Revoke(ctx, admin, issued.ID))
	denied = post(`{"request_id":"objective",` + base + `,"objective_key":"second","version":1,"deduction_basis_points":2000}`)
	require.NoError(t, denied.Body.Close())
	require.Equal(t, http.StatusUnauthorized, denied.StatusCode)
	var originalScore int
	require.NoError(t, pool.QueryRow(ctx, `SELECT sum(awarded_score) FROM score_awards WHERE assignment_id=$1`, f.AssignmentID).Scan(&originalScore))
	require.Equal(t, 200, originalScore)

}

func TestBScoreWorkerDoesNotPublishBeforeLockedObjectiveUpdate(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"first","value":100},{"name":"second","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var adminID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b race admin','admin','approved') RETURNING id`).Scan(&adminID))
	admin := identity.Principal{Kind: identity.User, SubjectID: adminID, Role: "admin"}
	store := postgres.NewBScoreStore(pool)
	publisher := "race-evaluator-" + f.CampaignID
	require.NoError(t, store.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: publisher, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	service := credentials.New(postgres.NewSecurityStore(pool))
	_, raw, err := service.Issue(ctx, admin, credentials.Token{Name: "evaluator", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: publisher, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	principal, err := service.Authenticate(ctx, raw)
	require.NoError(t, err)
	assignment, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	for _, objective := range []string{"first", "second"} {
		var eventID int64
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':'||$3,'flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID, objective).Scan(&eventID))
		_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':'||$5,'flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, eventID, f.CampaignID, f.AssignmentID, f.TeamID, objective)
		require.NoError(t, err)
	}
	for _, cmd := range []bscore.Command{
		{RequestID: "env", AssignmentID: f.AssignmentID, RevisionID: assignment.Assignment.ScenarioRevisionID, Generation: 0, Version: 1, BPS: basisPoints(1000)},
		{RequestID: "obj-v1", AssignmentID: f.AssignmentID, RevisionID: assignment.Assignment.ScenarioRevisionID, Generation: 0, ObjectiveKey: "second", Version: 1, BPS: basisPoints(2000)},
	} {
		_, err = store.Accept(ctx, principal, cmd)
		require.NoError(t, err)
	}
	require.NoError(t, store.Tick(ctx, 20))
	var thirdEvent int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':third','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&thirdEvent))
	_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':third','flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, thirdEvent, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	var root string
	require.NoError(t, pool.QueryRow(ctx, `SELECT progress_root FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&root))
	lockTx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer lockTx.Rollback(ctx)
	_, err = lockTx.Exec(ctx, `UPDATE bscore_objective_adjustments SET bps=3000,accepted_version=2,dirty=true WHERE progress_root=$1 AND objective_key='second'`, root)
	require.NoError(t, err)
	workerDone := make(chan error, 1)
	go func() { workerDone <- store.Tick(ctx, 20) }()
	deadline := time.Now().Add(5 * time.Second)
	var waiting bool
	for time.Now().Before(deadline) {
		err = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND datname=current_database() AND wait_event_type='Lock' AND query LIKE '%bscore_objective_adjustments%')`).Scan(&waiting)
		require.NoError(t, err)
		if waiting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	require.True(t, waiting, "B-score worker did not block on the in-flight objective update")
	require.NoError(t, lockTx.Commit(ctx))
	require.NoError(t, <-workerDone)
	snapshot, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.EqualValues(t, 250, snapshot.Standings[0].Score)
	require.Equal(t, int64(2), snapshot.Targets[0].Adjustments[0].Applied)
	require.Equal(t, 3000, snapshot.Targets[0].Adjustments[0].AppliedBPS)
	for _, award := range snapshot.Targets[0].Awards {
		if award.Objective == "second" {
			require.EqualValues(t, 70, award.Net)
		}
	}
}

func TestBScoreConcurrentReplayAndFreshBasis(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b race','admin','approved') RETURNING id`).Scan(&uid))
	admin := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	s := postgres.NewBScoreStore(pool)
	require.NoError(t, s.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: "race-" + f.CampaignID, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	svc := credentials.New(postgres.NewSecurityStore(pool))
	token, raw, e := svc.Issue(ctx, admin, credentials.Token{Name: "race", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "race-" + f.CampaignID, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, e)
	p, e := svc.Authenticate(ctx, raw)
	require.NoError(t, e)
	row, e := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, e)
	c := bscore.Command{RequestID: "same", AssignmentID: f.AssignmentID, RevisionID: row.Assignment.ScenarioRevisionID, Generation: row.Assignment.Generation, Version: 1, BPS: basisPoints(1000)}
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, err := s.Accept(ctx, p, c); errs <- err }()
	}
	for i := 0; i < 8; i++ {
		require.NoError(t, <-errs)
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM bscore_commands WHERE campaign_id=$1`, f.CampaignID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, s.Tick(ctx, 100))
	c.RequestID = "new"
	c.Version = 2
	c.BPS = basisPoints(2000)
	_, e = s.Accept(ctx, p, c)
	require.NoError(t, e)
	snap, e := s.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, e)
	require.Equal(t, 1000, snap.Targets[0].AppliedBPS)
	require.Equal(t, 2000, snap.Targets[0].BPS)
	require.Equal(t, "pending", snap.Targets[0].Status)
	require.NoError(t, svc.Revoke(ctx, admin, token.ID))
	_, e = s.Accept(ctx, p, c)
	require.ErrorIs(t, e, identity.ErrUnauthenticated)
	require.NoError(t, s.Tick(ctx, 100))
	_, e = pool.Exec(ctx, `UPDATE assignments SET score_included=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, e)
	require.NoError(t, s.Tick(ctx, 100))
	snap, e = s.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, e)
	require.Empty(t, snap.Targets)
}
