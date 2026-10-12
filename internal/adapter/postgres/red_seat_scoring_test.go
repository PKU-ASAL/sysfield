package postgres_test

import (
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/app/credentials"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestScoringUsesRedSeatInsteadOfEnvironmentTeam(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour), true)
	red := randomID(t, "red")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'red')`, f.CampaignID, red)
	require.NoError(t, err)
	// The old environment naming team is the blue observer. It is not the payee.
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	match := "match-" + f.AssignmentID
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, match, f.CampaignID, f.AssignmentID)
	require.NoError(t, err)
	for _, s := range []struct{ team, role string }{{red, "red"}, {f.TeamID, "blue"}} {
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, match+"-"+s.role, match, f.CampaignID, s.team, s.role)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, match)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	groupID := campaign.DeriveMatchGroupID(f.CampaignID, red)
	_, err = pool.Exec(ctx, `INSERT INTO match_groups(id,campaign_id,red_team_id,blue_team_id) VALUES($1,$2,$3,$4)`, groupID, f.CampaignID, red, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_group_environments(match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	key := []byte("red-seat-test-key")
	_, err = pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	value := canary.DeriveValue(key, f.AssignmentID, 0, "flag")
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, canary.ComputeDigest(key, value))
	require.NoError(t, err)
	svc := scoring.New(postgres.NewScoringStore(pool), key)
	p := identity.Principal{Kind: identity.Team, SubjectID: red, CampaignID: f.CampaignID, TeamID: red}
	r, err := svc.Submit(ctx, p, f.AssignmentID, string(value))
	require.NoError(t, err)
	require.Equal(t, "correct", r.Status)
	require.Equal(t, 100, r.ScoreDelta)
	// Credential issuance/authentication must use the same red-seat identity.
	// These are real entities: a blue seat exists but cannot receive a red award.
	_, err = pool.Exec(ctx, `UPDATE score_awards SET team_id=$2,red_seat_id=$3 WHERE assignment_id=$1`, f.AssignmentID, f.TeamID, match+"-blue")
	require.Error(t, err)
	credentialService := credentials.New(postgres.NewSecurityStore(pool))
	subject := p
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: red, AssignmentID: f.AssignmentID, Generation: 0}
	_, raw, err := credentialService.Issue(ctx, p, credentials.Token{Name: "red-agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	authenticated, err := credentialService.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, red, authenticated.TeamID)
	duplicate, err := svc.Submit(ctx, authenticated, f.AssignmentID, string(value))
	require.NoError(t, err)
	require.Equal(t, "already_solved", duplicate.Status)
	require.Zero(t, duplicate.ScoreDelta)
	row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, red, row.Assignment.RedTeamID)
	progress, err := svc.Progress(ctx, p, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, 100, progress.Score)
	// A blue observer cannot mint a red agent credential by naming the target.
	blueIssuer := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	blueSubject := blueIssuer
	blueSubject.Scopes = []string{authorization.FlagSubmit}
	blueSubject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID}
	_, _, err = credentialService.Issue(ctx, blueIssuer, credentials.Token{Name: "blue-forged-red", Principal: blueSubject, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)
	blueSubject.Scopes = []string{authorization.ObservationsRead, authorization.ObservationsExport}
	_, blueRaw, err := credentialService.Issue(ctx, blueIssuer, credentials.Token{Name: "blue-observer", Principal: blueSubject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	blueAgent, err := credentialService.Authenticate(ctx, blueRaw)
	require.NoError(t, err)
	require.Equal(t, f.TeamID, blueAgent.TeamID)
	_, err = svc.Submit(ctx, blueAgent, f.AssignmentID, string(value))
	require.ErrorIs(t, err, identity.ErrForbidden)
	subject.Scopes = []string{authorization.ObservationsRead}
	_, _, err = credentialService.Issue(ctx, p, credentials.Token{Name: "red-observer", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.ErrorIs(t, err, identity.ErrForbidden)
	subject.Scopes = []string{authorization.EnvironmentRead}
	_, _, err = credentialService.Issue(ctx, p, credentials.Token{Name: "red-old-scope", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.ErrorIs(t, err, identity.ErrForbidden)
	p.SubjectID = f.TeamID
	p.TeamID = f.TeamID
	_, err = svc.Submit(ctx, p, f.AssignmentID, string(value))
	require.ErrorIs(t, err, identity.ErrForbidden)
	_, err = svc.Progress(ctx, p, f.AssignmentID)
	require.ErrorIs(t, err, identity.ErrForbidden)
	totals, err := postgres.NewScoringStore(pool).TeamScores(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, map[string]int{red: 100}, totals)
}

func TestAwardRecipientCannotBeChangedToBlueOrAnotherMatch(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	key := []byte("award-key")
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, canary.ComputeDigest(key, "value"))
	require.NoError(t, err)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	_, err = scoring.New(postgres.NewScoringStore(pool), key).Submit(ctx, p, f.AssignmentID, "value")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE score_awards SET team_id='wrong' WHERE assignment_id=$1`, f.AssignmentID)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE score_awards SET red_seat_id='wrong' WHERE assignment_id=$1`, f.AssignmentID)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE score_awards SET seat_role='blue' WHERE assignment_id=$1`, f.AssignmentID)
	require.Error(t, err)
	other := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err = pool.Exec(ctx, `UPDATE score_awards SET red_seat_id=$2,team_id=$3 WHERE assignment_id=$1`, f.AssignmentID, "seat-"+other.AssignmentID, other.TeamID)
	require.Error(t, err, "real seat from a different match cannot receive award")
	_, err = pool.Exec(ctx, `UPDATE score_awards SET assignment_id=$2 WHERE assignment_id=$1`, f.AssignmentID, other.AssignmentID)
	require.Error(t, err)
}
