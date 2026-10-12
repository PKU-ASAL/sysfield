package postgres_test

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/migrations"
	"github.com/stretchr/testify/require"
)

func TestLegacyRedOnlyAssignmentKeepsItsOriginalTenant(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour))
	sql, err := migrations.FS.ReadFile("018_legacy_match_membership.sql")
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, string(sql))
	require.NoError(t, err)
	var tenant string
	require.NoError(t, tx.QueryRow(ctx, `SELECT match_group_id FROM match_group_environments WHERE assignment_id=$1`, f.AssignmentID).Scan(&tenant))
	require.Equal(t, campaign.DeriveMatchGroupID(f.CampaignID, f.TeamID), tenant)
}

func TestLegacyBlueSeatIsBackfilledIntoExactMatchMembership(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	blue := randomID(t, "blue")
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	setup, err := pool.Begin(ctx)
	require.NoError(t, err)
	matchID := "match-" + f.AssignmentID
	_, err = setup.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, matchID, f.CampaignID, f.AssignmentID)
	require.NoError(t, err)
	for _, seat := range []struct{ team, role string }{{f.TeamID, "red"}, {blue, "blue"}} {
		_, err = setup.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), matchID, f.CampaignID, seat.team, seat.role)
		require.NoError(t, err)
	}
	_, err = setup.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, matchID)
	require.NoError(t, err)
	require.NoError(t, setup.Commit(ctx))
	secondBlue := randomID(t, "blue")
	secondRevision := randomID(t, "rev")
	secondAssignment := randomID(t, "asg")
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, secondBlue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at) VALUES($1,$2,$3,$4,$5,'digest',now()+interval '1 hour')`, secondAssignment, f.CampaignID, f.TeamID, secondRevision, randomID(t, "cf"))
	require.NoError(t, err)
	secondMatch := "match-" + secondAssignment
	setup, err = pool.Begin(ctx)
	require.NoError(t, err)
	_, err = setup.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, secondMatch, f.CampaignID, secondAssignment)
	require.NoError(t, err)
	for _, seat := range []struct{ team, role string }{{f.TeamID, "red"}, {secondBlue, "blue"}} {
		_, err = setup.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), secondMatch, f.CampaignID, seat.team, seat.role)
		require.NoError(t, err)
	}
	_, err = setup.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, secondMatch)
	require.NoError(t, err)
	require.NoError(t, setup.Commit(ctx))
	var before int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_group_environments WHERE assignment_id=$1`, f.AssignmentID).Scan(&before))
	require.Zero(t, before)

	sql, err := migrations.FS.ReadFile("018_legacy_match_membership.sql")
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, string(sql))
	require.NoError(t, err)
	var tenant, observer string
	require.NoError(t, tx.QueryRow(ctx, `SELECT g.id,g.blue_team_id FROM match_group_environments e JOIN match_groups g ON g.id=e.match_group_id WHERE e.assignment_id=$1`, f.AssignmentID).Scan(&tenant, &observer))
	require.Equal(t, blue, observer)
	require.Equal(t, campaign.DeriveMatchGroupID(f.CampaignID, f.TeamID), tenant)
	var secondTenant, secondObserver string
	require.NoError(t, tx.QueryRow(ctx, `SELECT g.id,g.blue_team_id FROM match_group_environments e JOIN match_groups g ON g.id=e.match_group_id WHERE e.assignment_id=$1`, secondAssignment).Scan(&secondTenant, &secondObserver))
	require.Equal(t, secondBlue, secondObserver)
	require.NotEqual(t, tenant, secondTenant)
}

func TestLegacyOffensiveConflictingBlueSeatsStopMigration(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	revision := randomID(t, "rev")
	assignment := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, revision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, revision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at) VALUES($1,$2,$3,$4,$5,'digest',now()+interval '1 hour')`, assignment, f.CampaignID, f.TeamID, revision, randomID(t, "cf"))
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	matchID := "match-" + assignment
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, matchID, f.CampaignID, assignment)
	require.NoError(t, err)
	for _, seat := range []struct{ team, role string }{{f.TeamID, "red"}, {blue, "blue"}} {
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), matchID, f.CampaignID, seat.team, seat.role)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, matchID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	sql, err := migrations.FS.ReadFile("018_legacy_match_membership.sql")
	require.NoError(t, err)
	tx, err = pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, string(sql))
	require.ErrorContains(t, err, "conflicting offensive blue seats")
}
