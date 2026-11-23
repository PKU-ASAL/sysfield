package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	app "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scenariorelease"
	access "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type releaseFixture struct {
	pool    *pgxpool.Pool
	builder *buildcampaign.UseCase
	service *app.Service
	cid     string
	revs    []string
	teams   []identity.Principal
	ids     [][]string
	key     []byte
	admin   identity.Principal
}

func newReleaseFixture(t *testing.T, mode campaign.Mode) releaseFixture {
	t.Helper()
	ctx := t.Context()
	f := releaseFixture{pool: testPool(t), cid: randomID(t, "release"), key: []byte("release-test-key")}
	store := postgres.NewCampaignRepository(f.pool)
	f.builder = buildcampaign.New(postgres.NewScenarioStore(f.pool), store)
	f.service = app.New(store, coordination.NewResources())
	scenarios := []buildcampaign.ScenarioInput{}
	for i := range 3 {
		rev := randomID(t, "revision")
		f.revs = append(f.revs, rev)
		seedScenario(t, ctx, f.pool, rev)
		flags := `[{"name":"flag","value":100}]`
		if i == 0 {
			flags = `[{"name":"flag","value":100},{"name":"extra","value":0}]`
		}
		_, err := f.pool.Exec(ctx, `UPDATE scenarios SET canary_variable=$2 WHERE revision_id=$1`, rev, flags)
		require.NoError(t, err)
		input := buildcampaign.ScenarioInput{RevisionID: rev, DisplayName: rev}
		if i == 2 {
			input.Release = &release.Rule{Mode: release.Auto, Prerequisites: f.revs[:2]}
		}
		scenarios = append(scenarios, input)
	}
	_, err := f.builder.Build(ctx, f.key, buildcampaign.Input{CampaignID: f.cid, Name: "release", Mode: mode, ResetMax: 2, Scenarios: scenarios, WindowOpenAt: time.Now().Add(-time.Minute), WindowCloseAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)
	var blue string
	if mode == campaign.ModeAdversarial {
		blue = randomID(t, "blue")
		_, err = f.builder.AddTeam(ctx, f.key, buildcampaign.AddTeamInput{CampaignID: f.cid, TeamID: blue})
		require.NoError(t, err)
	}
	for range 2 {
		team := randomID(t, "red")
		_, err = f.builder.AddTeam(ctx, f.key, buildcampaign.AddTeamInput{CampaignID: f.cid, TeamID: team})
		require.NoError(t, err)
		if mode == campaign.ModeAdversarial {
			_, err = f.builder.CreatePairing(ctx, f.key, buildcampaign.PairingInput{CampaignID: f.cid, RedTeamID: team, BlueTeamID: blue})
			require.NoError(t, err)
		}
		f.teams = append(f.teams, identity.Principal{Kind: identity.Team, SubjectID: team, CampaignID: f.cid, TeamID: team})
		rows, e := postgres.NewAssignmentRepository(f.pool).ListAssignmentsForTeam(ctx, f.cid, team)
		require.NoError(t, e)
		ids := []string{}
		for _, row := range rows {
			ids = append(ids, row.Assignment.ID)
		}
		require.Len(t, ids, 3)
		f.ids = append(f.ids, ids)
	}
	ok, err := store.OpenCampaign(ctx, f.cid, scenarioChangeVersion(t, f.pool, f.cid), time.Now().Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	var admin string
	require.NoError(t, f.pool.QueryRow(ctx, `INSERT INTO users(name,role) VALUES('release admin','admin') RETURNING id`).Scan(&admin))
	f.admin = identity.Principal{Kind: identity.User, SubjectID: admin, Role: "admin"}
	return f
}
func (f releaseFixture) request(t *testing.T, mode release.Mode, revisions ...string) app.Request {
	return app.Request{CampaignID: f.cid, Key: randomID(t, "operation"), Reason: "test release", ExpectedVersion: scenarioChangeVersion(t, f.pool, f.cid), Mode: mode, RevisionIDs: revisions}
}
func (f releaseFixture) solve(t *testing.T, team, scenario int, objective string) {
	t.Helper()
	id := f.ids[team][scenario]
	result, err := postgres.NewScoringStore(f.pool).Submit(t.Context(), f.key, f.teams[team], id, string(canary.DeriveValue(f.key, id, 0, objective)))
	require.NoError(t, err)
	require.Contains(t, []string{"correct", "already_solved"}, result.Status)
}
func TestReleaseRequiresEveryObjectiveWithinExactMatch(t *testing.T) {
	for _, mode := range []campaign.Mode{campaign.ModeOffensive, campaign.ModeAdversarial} {
		t.Run(string(mode), func(t *testing.T) {
			f := newReleaseFixture(t, mode)
			ctx := t.Context()
			repo := postgres.NewAssignmentRepository(f.pool)
			check := func(team int, want bool) {
				row, err := repo.GetAssignment(ctx, f.ids[team][2])
				require.NoError(t, err)
				require.Equal(t, want, row.Release.Available)
			}
			check(0, false)
			_, err := repo.ActivateAssignment(ctx, f.cid, f.teams[0].TeamID, f.ids[0][2])
			require.Error(t, err)
			_, err = postgres.NewScoringStore(f.pool).Submit(ctx, f.key, f.teams[0], f.ids[0][2], string(canary.DeriveValue(f.key, f.ids[0][2], 0, "flag")))
			require.Error(t, err)
			f.solve(t, 0, 0, "flag")
			f.solve(t, 0, 1, "flag")
			check(0, false)
			f.solve(t, 0, 0, "extra")
			check(0, true)
			check(1, false)
			// Hidden score and a new generation do not reset objective lineage.
			_, err = f.pool.Exec(ctx, `UPDATE assignments SET score_included=false,generation=generation+1 WHERE id=$1`, f.ids[0][0])
			require.NoError(t, err)
			check(0, true)
			_, err = f.service.Change(ctx, f.request(t, release.ForceClosed, f.revs[0]), f.admin)
			require.NoError(t, err)
			check(0, true)
		})
	}
}
func TestReleaseCloseRevokesAllAccessAndReopenDoesNotRestoreCredentials(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	repo := postgres.NewAssignmentRepository(f.pool)
	_, err := f.service.Change(ctx, f.request(t, release.ForceOpen, f.revs[2]), f.admin)
	require.NoError(t, err)
	id := f.ids[0][2]
	_, err = repo.ActivateAssignment(ctx, f.cid, f.teams[0].TeamID, id)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, id)
	require.NoError(t, err)
	leaseStore := postgres.NewAccessStore(f.pool)
	_, err = leaseStore.ReserveLease(ctx, access.AccessLease{AssignmentID: id, PeerID: randomID(t, "peer"), Generation: 0, DestinationCIDRs: []string{"10.1.1.1/32"}, GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	row, err := repo.GetAssignment(ctx, id)
	require.NoError(t, err)
	packages := postgres.NewPackageStore(f.pool, f.key)
	require.NoError(t, packages.SavePackage(ctx, id, provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Minute), Payload: provision.Package{AssignmentID: id}}))
	subject := f.teams[0]
	subject.Bounds = identity.Bounds{CampaignID: f.cid, TeamID: subject.TeamID, AssignmentID: id}
	subject.Scopes = []string{authorization.FlagSubmit}
	tokens := credentials.New(postgres.NewSecurityStore(f.pool))
	token, raw, err := tokens.Issue(ctx, f.teams[0], credentials.Token{Name: "agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	request := f.request(t, release.ForceClosed, f.revs[2])
	out, err := f.service.Change(ctx, request, f.admin)
	require.NoError(t, err)
	require.Len(t, out.AssignmentIDs, 2)
	replay, err := f.service.Change(ctx, request, f.admin)
	require.NoError(t, err)
	require.Equal(t, out, replay)
	request.Reason = "changed"
	_, err = f.service.Change(ctx, request, f.admin)
	require.Error(t, err)
	row, err = repo.GetAssignment(ctx, id)
	require.NoError(t, err)
	require.False(t, row.Release.Available)
	require.True(t, row.Release.Closing)
	require.False(t, row.Assignment.Active)
	require.False(t, row.Assignment.Retired)
	var mappings int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM match_current_environments WHERE assignment_id=$1`, id).Scan(&mappings))
	require.Equal(t, 1, mappings)
	_, err = packages.ReadPackage(ctx, id)
	require.ErrorIs(t, err, provision.ErrNotPrepared)
	_, err = tokens.Authenticate(ctx, raw)
	require.Error(t, err)
	pending, err := leaseStore.PendingDeregistration(ctx)
	require.NoError(t, err)
	found := false
	for _, l := range pending {
		if l.AssignmentID == id {
			found = true
			_, ok, e := leaseStore.RecoverableLease(ctx, l.PeerID, time.Now())
			require.NoError(t, e)
			require.False(t, ok)
		}
	}
	require.True(t, found)
	_, _, err = tokens.Issue(ctx, f.teams[0], credentials.Token{Name: "blocked", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)
	_, err = f.service.Change(ctx, f.request(t, release.ForceOpen, f.revs[2]), f.admin)
	require.NoError(t, err)
	_, err = tokens.Authenticate(ctx, raw)
	require.Error(t, err, "old credential stays revoked")
	var revoked bool
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM api_credentials WHERE id=$1`, token.ID).Scan(&revoked))
	require.True(t, revoked)
	row, err = repo.GetAssignment(ctx, id)
	require.NoError(t, err)
	require.True(t, row.Release.Available)
	require.False(t, row.Assignment.Active, "opening grants permission, not activation")
	_, err = f.service.Change(ctx, f.request(t, release.Auto, f.revs[2]), f.admin)
	require.NoError(t, err)
	row, err = repo.GetAssignment(ctx, id)
	require.NoError(t, err)
	require.False(t, row.Release.Available)
}
func TestReleaseResetBlockerRollsBackWholeBatch(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	repo := postgres.NewAssignmentRepository(f.pool)
	id := f.ids[0][0]
	_, err := repo.ActivateAssignment(ctx, f.cid, f.teams[0].TeamID, id)
	require.NoError(t, err)
	_, err = repo.Admit(ctx, id, "reset", "test", f.admin, reset.Placement{})
	require.NoError(t, err)
	request := f.request(t, release.ForceClosed, f.revs[0], f.revs[1])
	_, err = f.service.Change(ctx, request, f.admin)
	var conflict *app.Conflict
	require.ErrorAs(t, err, &conflict)
	require.Contains(t, conflict.Blockers, id)
	require.Equal(t, request.ExpectedVersion, scenarioChangeVersion(t, f.pool, f.cid))
	for _, aid := range f.ids[0][:2] {
		row, e := repo.GetAssignment(ctx, aid)
		require.NoError(t, e)
		require.Equal(t, release.Auto, row.Release.Mode)
	}
}
func TestReleaseConcurrentActivationAndCloseCannotReopen(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	repo := postgres.NewAssignmentRepository(f.pool)
	request := f.request(t, release.ForceClosed, f.revs[0])
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, e := repo.ActivateAssignment(ctx, f.cid, f.teams[0].TeamID, f.ids[0][0])
		errs <- e
	}()
	go func() { defer wg.Done(); _, e := f.service.Change(ctx, request, f.admin); errs <- e }()
	wg.Wait()
	close(errs)
	successes := 0
	for e := range errs {
		if e == nil {
			successes++
		} else {
			var locked *release.Locked
			require.ErrorAs(t, e, &locked)
		}
	}
	require.GreaterOrEqual(t, successes, 1)
	row, err := repo.GetAssignment(ctx, f.ids[0][0])
	require.NoError(t, err)
	require.False(t, row.Assignment.Active)
	require.False(t, row.Release.Available)
	_, err = repo.ActivateAssignment(ctx, f.cid, f.teams[0].TeamID, f.ids[0][0])
	require.Error(t, err)
}
func TestReleaseImportMembershipAndRetirementAreGuarded(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	_, err := f.builder.RetireScenario(ctx, buildcampaign.ScenarioChange{CampaignID: f.cid, ExpectedVersion: scenarioChangeVersion(t, f.pool, f.cid), IdempotencyKey: "retire-pre", RevisionID: f.revs[0], Policy: "keep"})
	require.Error(t, err)
	// Another Match cannot receive a child without its prerequisites.
	g := newReleaseFixture(t, campaign.ModeAdversarial)
	_, err = g.builder.AddTeam(ctx, g.key, buildcampaign.AddTeamInput{CampaignID: g.cid, TeamID: "new-red"})
	require.NoError(t, err)
	var blue string
	require.NoError(t, g.pool.QueryRow(ctx, `SELECT blue_team_id FROM matches WHERE campaign_id=$1 LIMIT 1`, g.cid).Scan(&blue))
	_, err = g.builder.CreatePairing(ctx, g.key, buildcampaign.PairingInput{CampaignID: g.cid, RedTeamID: "new-red", BlueTeamID: blue, RevisionIDs: g.revs[2:]})
	require.Error(t, err)
	var count int
	require.NoError(t, g.pool.QueryRow(ctx, `SELECT count(*) FROM matches WHERE campaign_id=$1 AND red_team_id='new-red'`, g.cid).Scan(&count))
	require.Zero(t, count)
}
func TestReleaseAdminAndVersionChecks(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	req := f.request(t, release.ForceClosed, f.revs[0])
	_, err := f.service.Change(ctx, req, f.teams[0])
	require.ErrorIs(t, err, identity.ErrForbidden)
	req.ExpectedVersion++
	_, err = f.service.Change(ctx, req, f.admin)
	require.Error(t, err)
	req.ExpectedVersion--
	_, err = f.pool.Exec(ctx, `UPDATE users SET role='contestant' WHERE id=$1`, f.admin.SubjectID)
	require.NoError(t, err)
	_, err = f.service.Change(ctx, req, f.admin)
	require.ErrorIs(t, err, identity.ErrForbidden)
}
func TestReleaseZeroObjectiveAndCyclesDoNotCommit(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewCampaignRepository(pool)
	u := buildcampaign.New(postgres.NewScenarioStore(pool), store)
	a, b := randomID(t, "rev"), randomID(t, "rev")
	seedScenario(t, ctx, pool, a)
	seedScenario(t, ctx, pool, b)
	cid := randomID(t, "campaign")
	_, err := u.Build(ctx, []byte("key"), buildcampaign.Input{CampaignID: cid, Name: "invalid", Scenarios: []buildcampaign.ScenarioInput{{RevisionID: a}, {RevisionID: b, Release: &release.Rule{Prerequisites: []string{a}}}}, WindowOpenAt: time.Now(), WindowCloseAt: time.Now().Add(time.Hour)})
	require.Error(t, err)
	var exists bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaigns WHERE id=$1)`, cid).Scan(&exists))
	require.False(t, exists)
}

func TestReleasePauseKeepsCurrentMembership(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	repo := postgres.NewAssignmentRepository(f.pool)
	id := f.ids[0][0]
	_, err := repo.ControlEnvironment(t.Context(), controlRequest(t, repo, id, "pause"), f.admin)
	require.NoError(t, err)
	var current int
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT count(*) FROM match_current_environments WHERE assignment_id=$1`, id).Scan(&current))
	require.Equal(t, 1, current, "pause must not remove prerequisite membership")
	row, err := repo.GetAssignment(t.Context(), id)
	require.NoError(t, err)
	require.True(t, row.Release.Available)
	ok, err := repo.CompleteSuspend(t.Context(), id, row.Version)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = repo.ControlEnvironment(t.Context(), controlRequest(t, repo, id, "resume"), f.admin)
	require.NoError(t, err)
}

func TestReleaseRulesReorderDoesNotRewriteMatchHistory(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	// Exercise the prestart administration boundary without resource work.
	_, err := f.pool.Exec(ctx, `UPDATE campaigns SET state='committed' WHERE id=$1`, f.cid)
	require.NoError(t, err)
	var original int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT ordinal FROM match_environments WHERE assignment_id=$1`, f.ids[0][2]).Scan(&original))
	request := f.request(t, "")
	request.Rules = true
	request.Scenarios = []release.Scenario{
		{RevisionID: f.revs[2], Rule: release.Rule{Prerequisites: f.revs[:2]}},
		{RevisionID: f.revs[0]}, {RevisionID: f.revs[1]},
	}
	_, err = f.service.Change(ctx, request, f.admin)
	require.NoError(t, err)
	rows, err := postgres.NewAssignmentRepository(f.pool).ListAssignmentsForTeam(ctx, f.cid, f.teams[0].TeamID)
	require.NoError(t, err)
	require.Equal(t, f.ids[0][2], rows[0].Assignment.ID)
	require.Equal(t, 0, rows[0].Ordinal)
	var after int
	require.NoError(t, f.pool.QueryRow(ctx, `SELECT ordinal FROM match_environments WHERE assignment_id=$1`, f.ids[0][2]).Scan(&after))
	require.Equal(t, original, after)
	// Opening freezes the DAG, but mode controls remain available.
	_, err = f.pool.Exec(ctx, `UPDATE campaigns SET state='open' WHERE id=$1`, f.cid)
	require.NoError(t, err)
	request.Key = randomID(t, "rules")
	request.ExpectedVersion = scenarioChangeVersion(t, f.pool, f.cid)
	_, err = f.service.Change(ctx, request, f.admin)
	require.Error(t, err)
}

func TestReleaseFutureTeamInheritsClosedPolicy(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	_, err := f.service.Change(t.Context(), f.request(t, release.ForceClosed, f.revs...), f.admin)
	require.NoError(t, err)
	team := randomID(t, "late")
	_, err = f.builder.AddTeam(t.Context(), f.key, buildcampaign.AddTeamInput{CampaignID: f.cid, TeamID: team})
	require.NoError(t, err)
	rows, err := postgres.NewAssignmentRepository(f.pool).ListAssignmentsForTeam(t.Context(), f.cid, team)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	for _, row := range rows {
		require.False(t, row.Release.Available)
		require.False(t, row.Assignment.Active)
	}
}

func TestReleaseProgressAndRulesSurviveArchiveAndRejectedCatalogDeletion(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	f.solve(t, 0, 0, "flag")
	f.solve(t, 0, 0, "extra")
	f.solve(t, 0, 1, "flag")
	_, err := f.pool.Exec(t.Context(), `UPDATE campaigns SET state='archived' WHERE id=$1`, f.cid)
	require.NoError(t, err)
	// Upstream dev retains catalog foreign keys; migration 028 must not weaken
	// that invariant or erase progress when catalog removal is rejected.
	_, err = f.pool.Exec(t.Context(), `DELETE FROM scenarios WHERE revision_id=ANY($1)`, f.revs)
	require.ErrorContains(t, err, "foreign key constraint")
	row, err := postgres.NewAssignmentRepository(f.pool).GetAssignment(t.Context(), f.ids[0][2])
	require.NoError(t, err)
	require.True(t, row.Release.Available, "release projection is independent of lifecycle access")
	detail, err := postgres.NewCampaignRepository(f.pool).GetCampaignDetail(t.Context(), f.cid)
	require.NoError(t, err)
	require.ElementsMatch(t, f.revs[:2], detail.Scenarios[2].Release.Prerequisites)
	_, err = postgres.NewAssignmentRepository(f.pool).ActivateAssignment(t.Context(), f.cid, f.teams[0].TeamID, f.ids[0][2])
	require.Error(t, err, "release does not bypass archived lifecycle")
}

func TestReleaseConcurrentScoringAndClose(t *testing.T) {
	f := newReleaseFixture(t, campaign.ModeOffensive)
	ctx := t.Context()
	id := f.ids[0][0]
	request := f.request(t, release.ForceClosed, f.revs[0])
	scoringStore := postgres.NewScoringStore(f.pool)
	value := string(canary.DeriveValue(f.key, id, 0, "flag"))
	start := make(chan struct{})
	submit := make(chan error, 1)
	go func() { <-start; _, err := scoringStore.Submit(ctx, f.key, f.teams[0], id, value); submit <- err }()
	close(start)
	_, err := f.service.Change(ctx, request, f.admin)
	require.NoError(t, err)
	if err := <-submit; err != nil {
		var locked *release.Locked
		require.ErrorAs(t, err, &locked)
	}
	// Whichever request won, no subsequent score write can cross the fence.
	_, err = scoringStore.Submit(ctx, f.key, f.teams[0], id, value)
	var locked *release.Locked
	require.ErrorAs(t, err, &locked)
}
