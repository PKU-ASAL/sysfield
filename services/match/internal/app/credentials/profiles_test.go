package credentials

import (
	"context"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type recordingRepo struct{ created []Token }

func (r *recordingRepo) Create(_ context.Context, _ identity.Principal, t Token, _ string) error {
	r.created = append(r.created, t)
	return nil
}
func (*recordingRepo) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, identity.ErrUnauthenticated
}
func (*recordingRepo) List(context.Context, identity.Principal, string) ([]Token, error) {
	return nil, nil
}
func (*recordingRepo) Revoke(context.Context, identity.Principal, string) error { return nil }

var admin = identity.Principal{Kind: identity.User, SubjectID: "u1", Role: "admin"}

func TestProfilesHaveFixedIdentityAndScopes(t *testing.T) {
	repo := &recordingRepo{}
	svc := New(repo)
	for profile, want := range map[string][]string{
		"detector": {"analysis:observations:read"},
		"scorer":   {"scoring:read", "scoring:adjustment:write"},
	} {
		tok, raw, err := svc.IssueProfile(t.Context(), admin, "c1", profile, 30)
		require.NoError(t, err)
		require.NotEmpty(t, raw)
		require.Equal(t, identity.Service, tok.Principal.Kind)
		require.Equal(t, profile, tok.Principal.SubjectID, "the identity is the profile name, nothing else")
		require.Equal(t, want, tok.Principal.Scopes)
		require.Equal(t, identity.Bounds{CampaignID: "c1"}, tok.Principal.Bounds, "bound to one campaign only")
	}
}

func TestProfileScopesCannotBeAlteredThroughACaller(t *testing.T) {
	repo := &recordingRepo{}
	svc := New(repo)
	tok, _, err := svc.IssueProfile(t.Context(), admin, "c1", "scorer", 1)
	require.NoError(t, err)
	tok.Principal.Scopes[0] = "scenario:publish"
	again, _, err := svc.IssueProfile(t.Context(), admin, "c1", "scorer", 1)
	require.NoError(t, err)
	require.Equal(t, []string{"scoring:read", "scoring:adjustment:write"}, again.Principal.Scopes)
}

func TestUnknownProfilesAndBadInputsAreRejectedBeforeAnythingIsStored(t *testing.T) {
	repo := &recordingRepo{}
	svc := New(repo)
	for name, call := range map[string]func() error{
		"unknown profile": func() error { _, _, e := svc.IssueProfile(t.Context(), admin, "c1", "评分服务scorer", 1); return e },
		"no campaign":     func() error { _, _, e := svc.IssueProfile(t.Context(), admin, "", "scorer", 1); return e },
		"zero days":       func() error { _, _, e := svc.IssueProfile(t.Context(), admin, "c1", "scorer", 0); return e },
		"too many days":   func() error { _, _, e := svc.IssueProfile(t.Context(), admin, "c1", "scorer", 31); return e },
	} {
		require.Error(t, call(), name)
	}
	require.Empty(t, repo.created)
}
