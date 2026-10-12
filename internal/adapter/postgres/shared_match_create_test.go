package postgres_test

import (
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestCreateMatchAdversarialPersistsBothSeatsAndIsRetrySafe(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	red, blue := randomID(t, "red"), randomID(t, "blue")
	for _, team := range []string{red, blue} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, team)
		require.NoError(t, err)
	}
	_, err := pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	rev := f.RevisionID
	aid := randomID(t, "shared")
	assignment := campaign.Assignment{ID: aid, CampaignID: f.CampaignID, TeamID: red, ScenarioRevisionID: rev, SysboxRevision: "bundle", TopologyName: "cf-" + aid, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{red, blue}, RedTeamID: red, BlueTeamID: blue}
	result, err := postgres.NewCampaignRepository(pool).CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: rev, RedTeamID: red, BlueTeamID: blue, ReadyDeadlineAt: time.Now().Add(time.Hour)}, buildcampaign.AssignmentCommit{Assignment: assignment})
	require.NoError(t, err)
	require.Equal(t, "match-"+aid, result.MatchID)
	again, err := postgres.NewCampaignRepository(pool).CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: rev, RedTeamID: red, BlueTeamID: blue}, buildcampaign.AssignmentCommit{Assignment: assignment})
	require.NoError(t, err)
	require.Equal(t, result, again)
	var seats int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_seats WHERE match_id=$1`, result.MatchID).Scan(&seats))
	require.Equal(t, 2, seats)
}

func TestCreateMatchRejectsDifferentBlueSeatWithinOneOffensiveAggregate(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	blueA, blueB := randomID(t, "blue"), randomID(t, "blue")
	for _, team := range []string{blueA, blueB} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, team)
		require.NoError(t, err)
	}
	otherRevision := randomID(t, "rev")
	_, err := pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, otherRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, otherRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='offensive',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	create := func(revision, blue string) (string, error) {
		id := randomID(t, "asg")
		a := campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: blue, ScenarioRevisionID: revision, SysboxRevision: "bundle", TopologyName: "cf-" + id, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{f.TeamID, blue}}
		_, err := repo.CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: revision, RedTeamID: f.TeamID, BlueTeamID: blue}, buildcampaign.AssignmentCommit{Assignment: a})
		return id, err
	}
	_, err = create(f.RevisionID, blueA)
	require.NoError(t, err)
	second, err := create(otherRevision, blueB)
	require.ErrorContains(t, err, "blue seat")
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE id=$1`, second).Scan(&count))
	require.Zero(t, count)
}

func TestAdversarialPairingsGetDistinctAggregates(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	blueA, blueB := randomID(t, "blue"), randomID(t, "blue")
	for _, team := range []string{blueA, blueB} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, team)
		require.NoError(t, err)
	}
	otherRevision := randomID(t, "rev")
	_, err := pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, otherRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, otherRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	assignmentIDs := make([]string, 0, 2)
	for _, pair := range []struct{ revision, blue string }{{f.RevisionID, blueA}, {otherRevision, blueB}} {
		id := randomID(t, "asg")
		assignmentIDs = append(assignmentIDs, id)
		a := campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: pair.blue, ScenarioRevisionID: pair.revision, SysboxRevision: "bundle", TopologyName: "cf-" + id, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{f.TeamID, pair.blue}}
		_, err := repo.CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: pair.revision, RedTeamID: f.TeamID, BlueTeamID: pair.blue}, buildcampaign.AssignmentCommit{Assignment: a})
		require.NoError(t, err)
	}
	groups, err := repo.ListGroups(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Len(t, groups, 2)
	require.NotEqual(t, groups[0].ID, groups[1].ID)
	for _, group := range groups {
		require.NotEmpty(t, group.BlueTeamID)
		require.Len(t, group.Environments, 1)
	}
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='open' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, assignmentIDs[1], time.Now().Add(time.Hour))
	require.NoError(t, err, "adversarial red seat must be able to switch to its queued scenario")
	var active bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, assignmentIDs[1]).Scan(&active))
	require.True(t, active)
}

func TestCreatePairingRollsBackAllEnvironmentsOnLaterFailure(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	first := randomID(t, "asg")
	assignments := make([]buildcampaign.AssignmentCommit, 0, 2)
	for _, item := range []struct{ id, revision string }{{first, f.RevisionID}, {randomID(t, "asg"), "missing-revision"}} {
		a := campaign.Assignment{ID: item.id, CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: blue, ScenarioRevisionID: item.revision, SysboxRevision: "bundle", TopologyName: "cf-" + item.id, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{f.TeamID, blue}}
		assignments = append(assignments, buildcampaign.AssignmentCommit{Assignment: a})
	}
	_, err = postgres.NewCampaignRepository(pool).CreatePairing(ctx, buildcampaign.PairingInput{CampaignID: f.CampaignID, RedTeamID: f.TeamID, BlueTeamID: blue}, assignments)
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE id=$1`, first).Scan(&count))
	require.Zero(t, count)
}

func TestCreateMatchQueuesSecondScenarioForSameRedSeat(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	red := randomID(t, "red")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, red)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='offensive',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	ids := []string{randomID(t, "first"), randomID(t, "second")}
	for _, id := range ids {
		a := campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: red, ScenarioRevisionID: f.RevisionID, SysboxRevision: "bundle", TopologyName: "cf-" + id, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true}
		_, err = repo.CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: f.RevisionID, RedTeamID: red}, buildcampaign.AssignmentCommit{Assignment: a})
		require.NoError(t, err)
	}
	var first, second bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, ids[0]).Scan(&first))
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, ids[1]).Scan(&second))
	require.True(t, first)
	require.False(t, second)
}

func TestCreateMatchAllowsRedTeamWhenItOnlyObservesAnotherMatch(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	red, blue := randomID(t, "red"), randomID(t, "blue")
	for _, team := range []string{red, blue} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, team)
		require.NoError(t, err)
	}
	repo := postgres.NewCampaignRepository(pool)
	first := randomID(t, "first")
	_, err := repo.CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: f.RevisionID, RedTeamID: red, BlueTeamID: blue}, buildcampaign.AssignmentCommit{Assignment: campaign.Assignment{ID: first, CampaignID: f.CampaignID, TeamID: red, RedTeamID: red, BlueTeamID: blue, ScenarioRevisionID: f.RevisionID, SysboxRevision: "bundle", TopologyName: "cf-" + first, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{red, blue}}})
	require.NoError(t, err)
	second := randomID(t, "second")
	_, err = repo.CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: f.RevisionID, RedTeamID: blue}, buildcampaign.AssignmentCommit{Assignment: campaign.Assignment{ID: second, CampaignID: f.CampaignID, TeamID: blue, RedTeamID: blue, ScenarioRevisionID: f.RevisionID, SysboxRevision: "bundle", TopologyName: "cf-" + second, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{blue}}})
	require.NoError(t, err)
	var active bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, second).Scan(&active))
	require.True(t, active)
}

func TestCreateMatchRejectsWrongModeSeatsAndClosedCampaign(t *testing.T) {
	for _, tc := range []struct {
		name, mode, blue, state string
		want                    string
	}{
		{"offensive no blue", "offensive", "", "committed", ""},
		{"offensive blue", "offensive", "blue", "committed", ""},
		{"adversarial missing blue", "adversarial", "", "committed", "required seat missing"},
		{"closed", "offensive", "", "closed", "not accepting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := testPool(t)
			ctx := t.Context()
			f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
			red := randomID(t, "red")
			_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, red)
			require.NoError(t, err)
			var blue string
			if tc.blue != "" {
				blue = randomID(t, "blue")
				_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
				require.NoError(t, err)
			}
			_, err = pool.Exec(ctx, `UPDATE campaigns SET mode=$2,state=$3 WHERE id=$1`, f.CampaignID, tc.mode, tc.state)
			require.NoError(t, err)
			aid := randomID(t, "shared")
			a := campaign.Assignment{ID: aid, CampaignID: f.CampaignID, TeamID: red, ScenarioRevisionID: f.RevisionID, SysboxRevision: "bundle", TopologyName: "cf-" + aid, InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour), Active: true, ParticipantTeams: [2]string{red, blue}, RedTeamID: red, BlueTeamID: blue}
			_, err = postgres.NewCampaignRepository(pool).CreateMatch(ctx, buildcampaign.MatchInput{CampaignID: f.CampaignID, RevisionID: f.RevisionID, RedTeamID: red, BlueTeamID: blue}, buildcampaign.AssignmentCommit{Assignment: a})
			if tc.want == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want)
			}
		})
	}
}
