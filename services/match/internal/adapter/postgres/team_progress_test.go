package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestTeamProgressUsesStableMembershipAndAwardLineage(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"one","value":100},{"name":"two","value":20}]',generation=1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var event int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata) VALUES($1,$2,$2||':one','flag',100,now(),'{"generation":0}') RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&event))
	_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,match_id,red_seat_id) SELECT $1,$2,$3,$4,$3||':one','flag',100,now(),m.id,seat.id FROM assignment_match_scope m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' WHERE m.assignment_id=$3`, event, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,'unpaired','等待配对')`, f.CampaignID)
	require.NoError(t, err)
	page, err := postgres.NewScoringStore(pool).ProgressTeams(ctx, f.CampaignID, "", "", 25)
	require.NoError(t, err)
	require.Len(t, page.Teams, 2)
	for _, team := range page.Teams {
		if team.ID == f.TeamID {
			require.Len(t, team.Matches, 1)
			require.Len(t, team.Matches[0].Lanes, 1)
			lane := team.Matches[0].Lanes[0]
			require.Equal(t, 2, lane.Total)
			require.Equal(t, 1, lane.Solved)
			require.Equal(t, 1, lane.Generation)
			require.Equal(t, 0, *lane.Goals[0].AwardGeneration)
		} else {
			require.Empty(t, team.Matches)
		}
	}
	filtered, err := postgres.NewScoringStore(pool).ProgressTeams(ctx, f.CampaignID, "", "等待", 25)
	require.NoError(t, err)
	require.Len(t, filtered.Teams, 1)
	first, err := postgres.NewScoringStore(pool).ProgressTeams(ctx, f.CampaignID, "", "", 1)
	require.NoError(t, err)
	require.NotEmpty(t, first.Next)
	second, err := postgres.NewScoringStore(pool).ProgressTeams(ctx, f.CampaignID, first.Next, "", 1)
	require.NoError(t, err)
	require.Len(t, second.Teams, 1)
	require.NotEqual(t, first.Teams[0].ID, second.Teams[0].ID)
}

func TestRenameDoesNotChangeTeamIdentityAndRejectsStaleName(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var admin string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('admin','admin','approved') RETURNING id`).Scan(&admin))
	names := enrollment.Names{Store: postgres.NewTeamEnrollmentStore(pool)}
	request := enrollment.NameChange{CampaignID: f.CampaignID, TeamID: f.TeamID, Name: "新队名", ExpectedName: "test team", ActorID: admin}
	require.NoError(t, names.Rename(ctx, request))
	require.Error(t, names.Rename(ctx, request))
	var name string
	require.NoError(t, pool.QueryRow(ctx, `SELECT name FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID).Scan(&name))
	require.Equal(t, "新队名", name)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM team_identity_events WHERE campaign_id=$1 AND action='rename'`, f.CampaignID).Scan(&count))
	require.Equal(t, 1, count)
}
