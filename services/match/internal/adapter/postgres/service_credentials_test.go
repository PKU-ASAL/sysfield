package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestServiceCredentialIssuanceAndSuspension(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('service issuer','admin','approved') RETURNING id`).Scan(&uid))
	issuer := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	svc := credentials.New(postgres.NewSecurityStore(pool))
	token := credentials.Token{Name: "catalog", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "catalog", Scopes: []string{"scenario:read"}}}
	_, _, err := svc.Issue(ctx, issuer, token)
	require.ErrorIs(t, err, identity.ErrForbidden, "ordinary admin cannot issue global services")
	token.Principal.Bounds.CampaignID = f.CampaignID
	_, raw, err := svc.Issue(ctx, issuer, token)
	require.NoError(t, err)
	got, err := svc.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, f.CampaignID, got.Bounds.CampaignID)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, uid)
	require.NoError(t, err)
	_, err = svc.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, _, err = svc.Issue(ctx, issuer, token)
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestServiceCredentialManagementIsSeparateFromPersonalAccess(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	admins := make([]identity.Principal, 2)
	for i := range admins {
		var id string
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('manager','admin','approved') RETURNING id`).Scan(&id))
		admins[i] = identity.Principal{Kind: identity.User, SubjectID: id, Role: "admin"}
	}
	store := postgres.NewSecurityStore(pool)
	svc := credentials.New(store)
	token, raw, err := svc.Issue(ctx, admins[0], credentials.Token{Name: "bounded", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "catalog", Scopes: []string{"scenario:read"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	personal, err := svc.List(ctx, admins[1], "")
	require.NoError(t, err)
	require.Empty(t, personal)
	require.ErrorIs(t, svc.Revoke(ctx, admins[1], token.ID), identity.ErrForbidden)
	page, err := store.ListManagedServices(ctx, admins[1], credentials.ServiceFilter{CampaignID: f.CampaignID, Limit: 1})
	require.NoError(t, err)
	require.Len(t, page.Credentials, 1)
	require.Equal(t, token.ID, page.Credentials[0].ID)
	_, err = store.ListManagedServices(ctx, admins[1], credentials.ServiceFilter{Limit: 10})
	require.ErrorIs(t, err, identity.ErrForbidden)
	require.NoError(t, store.RevokeManagedService(ctx, admins[1], token.ID, "rotate"))
	_, err = svc.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	require.NoError(t, store.RevokeManagedService(ctx, admins[1], token.ID, "retry"))
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM security_events WHERE credential_id=$1 AND action='credential.service.revoke'`, token.ID).Scan(&count))
	require.Equal(t, 1, count)
	_, err = pool.Exec(ctx, `UPDATE users SET role='contestant' WHERE id=$1`, admins[1].SubjectID)
	require.NoError(t, err)
	_, err = store.ListManagedServices(ctx, admins[1], credentials.ServiceFilter{CampaignID: f.CampaignID, Limit: 10})
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestGlobalServiceRequiresSuperAdministratorManagement(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('root manager','super_admin','approved') RETURNING id`).Scan(&uid))
	root := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "super_admin"}
	store := postgres.NewSecurityStore(pool)
	svc := credentials.New(store)
	token, _, err := svc.Issue(ctx, root, credentials.Token{Name: "global", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "global-reader", Scopes: []string{"scenario:read"}}})
	require.NoError(t, err)
	page, err := store.ListManagedServices(ctx, root, credentials.ServiceFilter{Limit: 100})
	require.NoError(t, err)
	require.NotEmpty(t, page.Credentials)
	_, err = pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, uid)
	require.NoError(t, err)
	require.ErrorIs(t, store.RevokeManagedService(ctx, root, token.ID, "demoted"), identity.ErrForbidden)
	require.ErrorIs(t, svc.Revoke(ctx, root, token.ID), identity.ErrForbidden, "personal endpoint cannot bypass global management tier")
	_, err = pool.Exec(ctx, `UPDATE users SET role='super_admin' WHERE id=$1`, uid)
	require.NoError(t, err)
	require.NoError(t, store.RevokeManagedService(ctx, root, token.ID, "retired"))
}

func TestProfileCredentialsFollowTheNamedAdministrator(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	email := "ops-" + f.CampaignID + "@example.org"
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,email,role,status) VALUES('ops',$1,'admin','approved') RETURNING id`, email).Scan(&uid))
	var contestant string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,email,role,status) VALUES('c',$1,'contestant','approved') RETURNING id`, "c-"+f.CampaignID+"@example.org").Scan(&contestant))
	store := postgres.NewSecurityStore(pool)
	svc := credentials.New(store)

	for _, ref := range []string{uid, email, "  "} {
		_, err := store.ApprovedAdmin(ctx, ref)
		if ref == "  " {
			require.ErrorIs(t, err, identity.ErrForbidden)
		} else {
			require.NoError(t, err, ref)
		}
	}
	_, err := store.ApprovedAdmin(ctx, contestant)
	require.ErrorIs(t, err, identity.ErrForbidden, "only an approved administrator can issue")

	issuer, err := store.ApprovedAdmin(ctx, email)
	require.NoError(t, err)
	_, raw, err := svc.IssueProfile(ctx, issuer, f.CampaignID, "scorer", 30)
	require.NoError(t, err)
	got, err := svc.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, identity.Service, got.Kind)
	require.Equal(t, "scorer", got.SubjectID)
	require.Equal(t, f.CampaignID, got.Bounds.CampaignID)
	require.ElementsMatch(t, []string{"scoring:read", "scoring:adjustment:write"}, got.Scopes)

	_, _, err = svc.IssueProfile(ctx, issuer, "no-such-campaign", "detector", 30)
	require.Error(t, err, "a campaign that does not exist cannot get a credential")

	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, uid)
	require.NoError(t, err)
	_, err = svc.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated, "the credential must stop working with its administrator")
	_, err = store.ApprovedAdmin(ctx, email)
	require.ErrorIs(t, err, identity.ErrForbidden)
}
