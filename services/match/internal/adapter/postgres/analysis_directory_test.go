package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAnalysisDirectoryRetainsOwnershipAndServiceScope(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET retired_at=now(),active=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	repo := postgres.NewAssignmentRepository(pool)
	page, err := repo.ListAnalysisEnvironments(ctx, f.CampaignID, "", 1)
	require.NoError(t, err)
	require.Len(t, page.Environments, 1)
	require.Equal(t, f.AssignmentID, page.Environments[0].AssignmentID)
	require.Equal(t, f.TeamID, page.Environments[0].RedTeamID)
	require.True(t, page.Environments[0].Retired)
	empty, err := repo.ListAnalysisEnvironments(ctx, "another", "", 1)
	require.NoError(t, err)
	require.Empty(t, empty.Environments)
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('analysis issuer','admin','approved') RETURNING id`).Scan(&uid))
	svc := credentials.New(postgres.NewSecurityStore(pool))
	issuer := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	token, raw, err := svc.Issue(ctx, issuer, credentials.Token{Name: "analysis", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "analysis", Scopes: []string{"analysis:observations:read"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	_, err = svc.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.NoError(t, svc.Revoke(ctx, issuer, token.ID))
	_, err = svc.Authenticate(ctx, raw)
	require.Error(t, err)
}
