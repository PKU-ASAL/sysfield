package postgres_test

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestOffensiveEnrollmentUsesOneMatchAndSeatForItsEnvironments(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	team := randomID(t, "team")
	repo := postgres.NewCampaignRepository(pool)
	secondRevision := randomID(t, "rev")
	_, err := pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, err)
	a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}
	b := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: secondRevision, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}
	require.NoError(t, repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team, Name: "red"}, []buildcampaign.AssignmentCommit{{Assignment: a}, {Assignment: b}}))
	matchID := campaign.DeriveOffensiveMatchID(f.CampaignID, team)
	var seatCount, envCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_seats WHERE match_id=$1`, matchID).Scan(&seatCount))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_environments WHERE match_id=$1`, matchID).Scan(&envCount))
	require.Equal(t, 1, seatCount)
	require.Equal(t, 2, envCount)
}

func TestAdversarialPairingCommitsItsSeatsAndEnvironmentsAtomically(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: blue, ScenarioRevisionID: f.RevisionID, SysboxRevision: "bundle", TopologyName: randomID(t, "cf"), InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour)}
	result, err := postgres.NewCampaignRepository(pool).CreatePairing(ctx, buildcampaign.PairingInput{CampaignID: f.CampaignID, RedTeamID: f.TeamID, BlueTeamID: blue}, []buildcampaign.AssignmentCommit{{Assignment: a}})
	require.NoError(t, err)
	require.Equal(t, []string{a.ID}, result.AssignmentIDs)
	var seats, environments int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_seats WHERE match_id=$1`, result.MatchID).Scan(&seats))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_environments WHERE match_id=$1`, result.MatchID).Scan(&environments))
	require.Equal(t, 2, seats)
	require.Equal(t, 1, environments)
	var active bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, a.ID).Scan(&active))
	require.True(t, active, "committed pairing must start its first environment when the campaign opens")
}

func TestAdversarialPairingsUseDistinctMatchesAndSharedRedCapacity(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	blueA, blueB := randomID(t, "blue"), randomID(t, "blue")
	for _, blue := range []string{blueA, blueB} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
		require.NoError(t, err)
	}
	secondRevision := randomID(t, "rev")
	_, err := pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	var ids []string
	for _, pairing := range []struct{ blue, revision string }{{blueA, f.RevisionID}, {blueB, secondRevision}} {
		a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: pairing.blue, ScenarioRevisionID: pairing.revision, SysboxRevision: "bundle", TopologyName: randomID(t, "cf"), InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour)}
		result, err := repo.CreatePairing(ctx, buildcampaign.PairingInput{CampaignID: f.CampaignID, RedTeamID: f.TeamID, BlueTeamID: pairing.blue}, []buildcampaign.AssignmentCommit{{Assignment: a}})
		require.NoError(t, err)
		ids = append(ids, result.MatchID)
	}
	require.NotEqual(t, ids[0], ids[1])
	var active int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments a JOIN match_environments e ON e.assignment_id=a.id WHERE e.match_id=ANY($1) AND a.active`, ids).Scan(&active))
	require.Equal(t, 1, active)
}

func TestAdversarialMatchCannotGainScenariosAfterCreation(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	secondRevision := randomID(t, "rev")
	_, err = pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	input := buildcampaign.PairingInput{CampaignID: f.CampaignID, RedTeamID: f.TeamID, BlueTeamID: blue}
	create := func(revision string) (buildcampaign.PairingResult, error) {
		a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: f.TeamID, RedTeamID: f.TeamID, BlueTeamID: blue, ScenarioRevisionID: revision, SysboxRevision: "bundle", TopologyName: randomID(t, "cf"), InputsDigest: "digest", ReadyDeadlineAt: time.Now().Add(time.Hour)}
		return repo.CreatePairing(ctx, input, []buildcampaign.AssignmentCommit{{Assignment: a}})
	}
	first, err := create(f.RevisionID)
	require.NoError(t, err)
	_, err = create(secondRevision)
	require.ErrorContains(t, err, "pairing already exists")
	var environments int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_environments WHERE match_id=$1`, first.MatchID).Scan(&environments))
	require.Equal(t, 1, environments)
}

func TestFinalizedMatchSeatsAndPairingCannotChange(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	matchID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'blue')`, matchID+"-blue", matchID, f.CampaignID, blue)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE match_seats SET team_id=$2 WHERE match_id=$1 AND role='red'`, matchID, blue)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE matches SET red_team_id=$2 WHERE id=$1`, matchID, blue)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE match_environments SET ordinal=ordinal+1 WHERE assignment_id=$1`, f.AssignmentID)
	require.Error(t, err)
}

func TestMatchRequiresAtLeastOneEnvironment(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	matchID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id) VALUES($1,$2,$3)`, matchID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'red')`, matchID+"-red", matchID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	require.ErrorContains(t, tx.Commit(ctx), "Match requires mode-appropriate fixed seats")
}
