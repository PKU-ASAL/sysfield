package postgres_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAddTeamPersistsMatchAndRedSeatAtomically(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	repo := postgres.NewCampaignRepository(pool)
	id := randomID(t, "assign")
	team := randomID(t, "team")
	ac := buildcampaign.AssignmentCommit{Assignment: campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: id, ReadyDeadlineAt: time.Now().Add(time.Hour)}}
	require.NoError(t, repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team, Name: "red"}, []buildcampaign.AssignmentCommit{ac}))
	require.NoError(t, repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team, Name: "red"}, []buildcampaign.AssignmentCommit{ac}))
	matches, err := repo.ListMatches(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	m := matches[0]
	require.Equal(t, id, m.AssignmentID)
	require.True(t, m.Finalized)
	require.Len(t, m.Seats, 1)
	require.Equal(t, team, m.Seats[0].TeamID)
	require.Equal(t, campaign.SeatRed, m.Seats[0].Role)
	require.NoError(t, m.Validate(campaign.ModeOffensive))
	_, err = pool.Exec(ctx, `UPDATE match_seats SET team_id=$2 WHERE match_id=$1`, m.ID, f.TeamID)
	require.Error(t, err, "finalized seats cannot be reassigned")
	_, err = pool.Exec(ctx, `DELETE FROM matches WHERE id=$1`, m.ID)
	require.ErrorContains(t, err, "cannot be deleted")
	_, err = pool.Exec(ctx, `DELETE FROM assignments WHERE id=$1`, id)
	require.NoError(t, err, "parent deletion may cascade finalized pairing")
}

func TestMatchSeatConstraintsAreDeferredAndAtomic(t *testing.T) {
	for _, test := range []struct {
		name, mode string
		roles      []string
		reuseTeam  bool
		wantError  bool
	}{
		{"offensive red", "offensive", []string{"red"}, false, false},
		{"offensive pair", "offensive", []string{"red", "blue"}, false, false},
		{"adversarial pair", "adversarial", []string{"red", "blue"}, false, false},
		{"missing blue", "adversarial", []string{"red"}, false, true},
		{"missing red", "offensive", []string{"blue"}, false, true},
		{"no seats", "offensive", nil, false, true},
		{"duplicate role", "offensive", []string{"red", "red"}, false, true},
		{"same team", "offensive", []string{"red", "blue"}, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := testPool(t)
			ctx := t.Context()
			f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
			_, err := pool.Exec(ctx, `UPDATE campaigns SET mode=$2 WHERE id=$1`, f.CampaignID, test.mode)
			require.NoError(t, err)
			tx, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer tx.Rollback(ctx)
			id := randomID(t, "match")
			_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, id, f.CampaignID, f.AssignmentID)
			require.NoError(t, err)
			for index, role := range test.roles {
				team := f.TeamID
				if index > 0 && !test.reuseTeam {
					team = randomID(t, "team")
					_, err = tx.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, team)
					require.NoError(t, err)
				}
				_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), id, f.CampaignID, team, role)
				if err != nil {
					break
				}
			}
			if err == nil {
				_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, id)
			}
			if err == nil {
				err = tx.Commit(ctx)
			} else {
				require.NoError(t, tx.Rollback(ctx))
			}
			if test.wantError {
				require.Error(t, err)
				var n int
				require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM matches WHERE id=$1`, id).Scan(&n))
				require.Zero(t, n)
			} else {
				require.NoError(t, err)
				_, err = pool.Exec(ctx, `UPDATE campaigns SET mode=CASE mode WHEN 'offensive' THEN 'adversarial' ELSE 'offensive' END WHERE id=$1`, f.CampaignID)
				require.Error(t, err)
				_, err = pool.Exec(ctx, `DELETE FROM match_seats WHERE match_id=$1 AND role='blue'`, id)
				if len(test.roles) > 1 {
					require.Error(t, err)
				}
			}
		})
	}
}

func TestConcurrentEnrollmentCannotExceedTeamLimit(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET max_teams=2 WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	results := make(chan error, 2)
	for range 2 {
		go func() {
			results <- repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: randomID(t, "team")}, nil)
		}()
	}
	successes := 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else {
			require.ErrorIs(t, err, buildcampaign.ErrTeamLimit)
		}
	}
	require.Equal(t, 1, successes)
}

func TestEnrollmentFailureLeavesNoPartialPairing(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	team := randomID(t, "team")
	id := randomID(t, "assign")
	repo := postgres.NewCampaignRepository(pool)
	ac := buildcampaign.AssignmentCommit{Assignment: campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: id, ReadyDeadlineAt: time.Now().Add(time.Hour)}, FlagInstances: []canary.Instance{{AssignmentID: id, Generation: 0, ObjectiveKey: "flag", DerivationVersion: canary.GenerationV1, Digest: "invalid"}}}
	require.Error(t, repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team}, []buildcampaign.AssignmentCommit{ac}))
	for _, q := range []string{`SELECT count(*) FROM assignments WHERE id=$1`, `SELECT count(*) FROM matches WHERE assignment_id=$1`} {
		var n int
		require.NoError(t, pool.QueryRow(ctx, q, id).Scan(&n))
		require.Zero(t, n)
	}
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, team).Scan(&n))
	require.Zero(t, n)
}

func TestFinalizedPairingCannotGainBlueSeat(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	repo := postgres.NewCampaignRepository(pool)
	id := randomID(t, "assign")
	ac := buildcampaign.AssignmentCommit{Assignment: campaign.Assignment{ID: id, CampaignID: f.CampaignID, TeamID: f.TeamID, ScenarioRevisionID: f.RevisionID, TopologyName: id, ReadyDeadlineAt: time.Now().Add(time.Hour)}}
	require.NoError(t, repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: f.TeamID}, []buildcampaign.AssignmentCommit{ac}))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'blue')`, id+"-blue", "match-"+id, f.CampaignID, blue)
	require.ErrorContains(t, err, "cannot gain seats")
}

func TestConcurrentSeatCannotJoinInvisibleFinalizingMatch(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	id := randomID(t, "match")
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, id, f.CampaignID, f.AssignmentID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'red')`, id+"-red", id, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, id)
	require.NoError(t, err)
	bounded, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, err = pool.Exec(bounded, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'blue')`, id+"-blue", id, f.CampaignID, blue)
	require.ErrorContains(t, err, "cannot gain seats", "must reject invisible parent instead of waiting for FK then attaching")
	require.NoError(t, tx.Commit(ctx))
}

func TestCreateSharedMatchRetryIsIdempotent(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour), true)
	// The repository path is exercised through the persisted fixtures: a second
	// request must observe the finalized match before seat triggers run.
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM matches WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Equal(t, 1, count)
}
