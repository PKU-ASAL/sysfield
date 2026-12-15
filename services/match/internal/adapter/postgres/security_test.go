package postgres_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/httpapi"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/uaaa"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func TestAPICredentialLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	store := postgres.NewSecurityStore(pool)
	service := credentials.New(store)
	issuer := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	var generation int
	require.NoError(t, pool.QueryRow(ctx, `SELECT generation FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&generation))
	subject := issuer
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID, Generation: generation}
	issue := func() (credentials.Token, string) {
		t.Helper()
		token, raw, err := service.Issue(ctx, issuer, credentials.Token{Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
		require.NoError(t, err)
		return token, raw
	}
	token, raw := issue()
	p, err := service.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, token.ID, p.TokenID)
	var stored string
	require.NoError(t, pool.QueryRow(ctx, `SELECT token_hash FROM api_credentials WHERE id=$1`, token.ID).Scan(&stored))
	require.NotEqual(t, raw, stored)
	require.NoError(t, service.Revoke(ctx, issuer, token.ID))
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, raw = issue()
	_, err = pool.Exec(ctx, `UPDATE assignments SET generation=generation+1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
}

func TestAgentCredentialRequiresActiveReadyAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewSecurityStore(pool)
	service := credentials.New(store)
	issuer := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	subject := issuer
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID, Generation: 0}
	input := credentials.Token{Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(30 * time.Minute)}

	_, _, err := service.Issue(ctx, issuer, input)
	require.ErrorIs(t, err, credentials.ErrNotReady)

	_, err = pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	_, raw, err := service.Issue(ctx, issuer, input)
	require.NoError(t, err)
	_, err = service.Authenticate(ctx, raw)
	require.NoError(t, err)

	_, err = pool.Exec(ctx, "UPDATE assignments SET active=false WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, _, err = service.Issue(ctx, issuer, input)
	require.ErrorIs(t, err, credentials.ErrNotReady)
}

func TestContestantPortalCredentialLifecycle(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	store := postgres.NewSecurityStore(pool)
	service := credentials.New(store)
	issuer := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	portal := identity.Principal{
		Kind:      identity.Team,
		SubjectID: f.TeamID,
		Scopes:    append([]string(nil), authorization.ContestantPortalScopes...),
		Bounds:    identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID},
	}
	token, raw, err := service.Issue(ctx, issuer, credentials.Token{Name: "选手门户", Principal: portal, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	p, err := service.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.Equal(t, f.CampaignID, p.CampaignID)
	require.Equal(t, f.TeamID, p.TeamID)
	require.Empty(t, p.Bounds.AssignmentID)
	require.ElementsMatch(t, authorization.ContestantPortalScopes, p.Scopes)

	partial := portal
	partial.Scopes = []string{authorization.PortalRead}
	_, _, err = service.Issue(ctx, issuer, credentials.Token{Name: "partial", Principal: partial, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)

	other := issuer
	other.TeamID = "another-team"
	_, _, err = service.Issue(ctx, other, credentials.Token{Name: "another", Principal: portal, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)

	// The portal credential may delegate a narrower, single-assignment flag
	// credential for the same team; it may not widen itself.
	var generation int
	require.NoError(t, pool.QueryRow(ctx, `SELECT generation FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&generation))
	child := identity.Principal{
		Kind:      p.Kind,
		SubjectID: p.SubjectID,
		Scopes:    []string{authorization.FlagSubmit},
		Bounds:    identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID, Generation: generation},
	}
	delegated := credentials.Token{Name: "delegated", Principal: child, ExpiresAt: time.Now().Add(time.Minute)}
	_, _, err = service.Issue(ctx, p, delegated)
	require.ErrorIs(t, err, credentials.ErrNotReady, "assignment delegation must wait for active+ready")
	_, err = pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	_, childRaw, err := service.Issue(ctx, p, delegated)
	require.NoError(t, err)
	cp, err := service.Authenticate(ctx, childRaw)
	require.NoError(t, err)
	require.Equal(t, f.AssignmentID, cp.Bounds.AssignmentID)
	require.Equal(t, []string{authorization.FlagSubmit}, cp.Scopes)

	broader := portal
	_, _, err = service.Issue(ctx, p, credentials.Token{Name: "widen", Principal: broader, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)
	otherAssignment := child
	otherAssignment.Bounds.TeamID = "another-team"
	_, _, err = service.Issue(ctx, p, credentials.Token{Name: "cross-team", Principal: otherAssignment, ExpiresAt: time.Now().Add(time.Minute)})
	require.Error(t, err)

	_, err = pool.Exec(ctx, `INSERT INTO provisioned_packages(assignment_id,assignment_version,encrypted_payload,expires_at) VALUES($1,0,'ciphertext',now()+interval '1 hour')`, f.AssignmentID)
	require.NoError(t, err)

	require.NoError(t, service.Revoke(ctx, issuer, token.ID))
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, err = service.Authenticate(ctx, childRaw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated, "revoking the portal credential must revoke its delegated assignment credential")
	var packages int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM provisioned_packages WHERE assignment_id=$1`, f.AssignmentID).Scan(&packages))
	require.Zero(t, packages, "revoking the credential must invalidate the cached package")
}

func TestOffensiveObserverCredentialRevokesWithMatchBinding(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	require.NoError(t, postgres.NewCampaignRepository(pool).SetObserver(ctx, f.CampaignID, groupID, blue))
	issuer := identity.Principal{Kind: identity.Team, SubjectID: blue, CampaignID: f.CampaignID, TeamID: blue}
	subject := issuer
	subject.Scopes = []string{authorization.ObservationsRead, authorization.ObservationsExport}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: blue, AssignmentID: f.AssignmentID}
	service := credentials.New(postgres.NewSecurityStore(pool))
	_, raw, err := service.Issue(ctx, issuer, credentials.Token{Name: "observer", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = service.Authenticate(ctx, raw)
	require.NoError(t, err)
	require.NoError(t, postgres.NewCampaignRepository(pool).SetObserver(ctx, f.CampaignID, groupID, ""))
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
}

func TestRetirementRevokesObserverCredentialsAndCompetitorInventory(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	require.NoError(t, postgres.NewCampaignRepository(pool).SetObserver(ctx, f.CampaignID, groupID, blue))
	issuer := identity.Principal{Kind: identity.Team, SubjectID: blue, CampaignID: f.CampaignID, TeamID: blue}
	subject := issuer
	subject.Scopes = []string{authorization.ObservationsRead, authorization.ObservationsExport}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: blue, AssignmentID: f.AssignmentID}
	service := credentials.New(postgres.NewSecurityStore(pool))
	in := credentials.Token{Name: "observer", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)}
	_, raw, err := service.Issue(ctx, issuer, in)
	require.NoError(t, err)
	_, err = service.Authenticate(ctx, raw)
	require.NoError(t, err)
	reader := postgres.NewAssignmentRepository(pool)
	rows, err := reader.ListAssignmentsForTeam(ctx, f.CampaignID, blue)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	_, err = pool.Exec(ctx, `UPDATE assignments SET retired_at=now(),active=false,history_visible=true WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	for _, team := range []string{blue, f.TeamID} {
		rows, err = reader.ListAssignmentsForTeam(ctx, f.CampaignID, team)
		require.NoError(t, err)
		require.Empty(t, rows)
	}
	_, err = service.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, _, err = service.Issue(ctx, issuer, in)
	require.Error(t, err)
	rows, err = reader.ListAssignments(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Len(t, rows, 1, "administrators retain the retired assignment")
	require.True(t, rows[0].Assignment.Retired)
}

func TestCredentialRevalidatesMembershipAndArchive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var userID string
	err := pool.QueryRow(ctx, `INSERT INTO users(name,status) VALUES($1,'approved') RETURNING id`, "Test").Scan(&userID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, userID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	s := credentials.New(postgres.NewSecurityStore(pool))
	p := identity.Principal{Kind: identity.User, SubjectID: userID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	subject := p
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID}
	token, raw, err := s.Issue(ctx, p, credentials.Token{Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, raw)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, userID)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, err = pool.Exec(ctx, `UPDATE users SET status='approved' WHERE id=$1`, userID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=NULL WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, userID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = s.Authenticate(ctx, raw)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
	other := p
	require.NoError(t, pool.QueryRow(ctx, `SELECT gen_random_uuid()`).Scan(&other.SubjectID))
	require.ErrorIs(t, s.Revoke(ctx, other, token.ID), identity.ErrForbidden)
}

func TestBearerSubmissionHTTPAndRevocation(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	store := postgres.NewSecurityStore(pool)
	creds := credentials.New(store)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	subject := p
	subject.Scopes = []string{authorization.FlagSubmit}
	subject.Bounds = identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID}
	token, raw, err := creds.Issue(ctx, p, credentials.Token{Name: "Agent", Principal: subject, ExpiresAt: time.Now().Add(time.Minute)})
	require.NoError(t, err)
	api := httpapi.New(httpapi.Dependencies{Sessions: store, Credentials: creds, Scoring: scoring.New(postgres.NewScoringStore(pool), []byte("key")), Assignments: postgres.NewAssignmentRepository(pool)})
	request := func(method, path, secret string) int {
		r := httptest.NewRequest(method, path, strings.NewReader(`{"flag":"wrong"}`))
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w.Code
	}
	_, submitErr := scoring.New(postgres.NewScoringStore(pool), []byte("key")).Submit(ctx, subject, f.AssignmentID, "wrong")
	require.NoError(t, submitErr)
	require.Equal(t, 200, request("POST", "/v1/contestant/assignments/"+f.AssignmentID+"/submit", raw))
	require.Equal(t, 403, request("GET", "/v1/assignments/"+f.AssignmentID, raw))
	require.Equal(t, 403, request("POST", "/v1/credentials", raw))
	require.NoError(t, creds.Revoke(ctx, p, token.ID))
	require.Equal(t, 401, request("POST", "/v1/contestant/assignments/"+f.AssignmentID+"/submit", raw))
}

func TestBrowserCSRFAndServiceCredential(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	var userID string
	err := pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES($1,'super_admin','approved') RETURNING id`, "Admin").Scan(&userID)
	require.NoError(t, err)
	sessions := postgres.NewIdentityRepository(pool)
	rawSession := "session-" + userID
	require.NoError(t, sessions.SaveSession(ctx, browserauth.Session{TokenHash: credentials.Hash(rawSession), User: browserauth.User{ID: userID}, ExpiresAt: time.Now().Add(time.Hour)}))
	store := postgres.NewSecurityStore(pool)
	key := []byte("01234567890123456789012345678901")
	api := httpapi.New(httpapi.Dependencies{Sessions: store, Credentials: credentials.New(store), Scenarios: postgres.NewScenarioStore(pool), MasterKey: key})
	require.NoError(t, api.WithOAuth(ctx, uaaa.Config{Scope: "openid", ClientID: "test", ClientSecret: "test", AuthorizeURL: "https://identity.test/authorize", TokenURL: "https://identity.test/token", UserInfoURL: "https://identity.test/userinfo", Issuer: "https://identity.test", JWKSURL: "https://identity.test/jwks", RedirectURL: "https://platform.test/auth/oauth/callback", StudentIDKey: "student_id"}, sessions))
	body := `{"name":"sampler","service":"sampler","scopes":["scenario:read"],"expires_at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"}`
	request := func(csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://platform.test/v1/credentials", strings.NewReader(body))
		r.AddCookie(&http.Cookie{Name: authentication.UserCookie, Value: rawSession})
		r.Header.Set("Origin", "https://platform.test")
		r.Header.Set("X-CSRF-Token", csrf)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 403, request("wrong").Code)
	response := request(authentication.CSRF(key, credentials.Hash(rawSession)))
	require.Equal(t, 201, response.Code, response.Body.String())
	var result struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &result))
	p, err := credentials.New(store).Authenticate(ctx, result.Token)
	require.NoError(t, err)
	require.Equal(t, identity.Service, p.Kind)
	rev := randomID(t, "service-revision")
	seedScenario(t, ctx, pool, rev)
	req := httptest.NewRequest("GET", "/v1/scenarios/"+rev, nil)
	req.Header.Set("Authorization", "Bearer "+result.Token)
	res := httptest.NewRecorder()
	api.ServeHTTP(res, req)
	require.Equal(t, 200, res.Code, res.Body.String())

	require.NoError(t, authorization.Check(p, authorization.ScenarioRead, identity.Bounds{}))
	require.ErrorIs(t, authorization.Check(p, authorization.ScenarioPublish, identity.Bounds{}), identity.ErrForbidden)
	_, err = pool.Exec(ctx, `UPDATE users SET role='contestant' WHERE id=$1`, userID)
	require.NoError(t, err)
	_, err = credentials.New(store).Authenticate(ctx, result.Token)
	require.ErrorIs(t, err, identity.ErrUnauthenticated)
}
