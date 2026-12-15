package credentials

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type memoryStore struct {
	hash    string
	token   Token
	revoked bool
}

func (s *memoryStore) Create(_ context.Context, _ identity.Principal, t Token, h string) error {
	s.hash = h
	s.token = t
	return nil
}
func (s *memoryStore) Authenticate(_ context.Context, h string) (identity.Principal, error) {
	if h != s.hash || s.revoked {
		return identity.Principal{}, ErrInvalid
	}
	return s.token.Principal, nil
}
func (s *memoryStore) List(context.Context, identity.Principal, string) ([]Token, error) {
	return []Token{s.token}, nil
}
func (s *memoryStore) Revoke(context.Context, identity.Principal, string) error {
	s.revoked = true
	return nil
}
func TestOpaqueCredentialLifecycle(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{}
	s := New(store)
	p := identity.Principal{Kind: identity.Team, SubjectID: "team"}
	token, raw, err := s.Issue(ctx, p, Token{Name: "Agent", Principal: identity.Principal{Scopes: []string{"flag:submit"}}, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 46 || store.hash == raw || store.hash != Hash(raw) {
		t.Fatal("unsafe secret storage")
	}
	if _, err = s.Authenticate(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Authenticate(ctx, raw+"x"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if err = s.Revoke(ctx, p, token.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Authenticate(ctx, raw); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	p.TokenID = "delegated"
	if _, _, err = s.Issue(ctx, p, token); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("delegated token may mint credentials")
	}
}

type revokeStore struct{ called bool }

func (s *revokeStore) Create(context.Context, identity.Principal, Token, string) error {
	return nil
}
func (s *revokeStore) Authenticate(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, nil
}
func (s *revokeStore) List(context.Context, identity.Principal, string) ([]Token, error) {
	return nil, nil
}
func (s *revokeStore) Revoke(context.Context, identity.Principal, string) error {
	s.called = true
	return nil
}

func TestRevokeIssuedSeparatesCompensationFromTheHTTPCapability(t *testing.T) {
	portal := identity.Principal{
		Kind:      identity.Team,
		SubjectID: "team",
		TokenID:   "portal",
		Scopes:    authorization.ContestantPortalScopes,
	}
	session := identity.Principal{Kind: identity.User, SubjectID: "user"}

	for _, tc := range []struct {
		name   string
		call   func(*Service, *revokeStore) error
		want   error
		called bool
	}{
		{
			name: "HTTP revoke rejects a portal credential",
			call: func(s *Service, _ *revokeStore) error {
				return s.Revoke(context.Background(), portal, "child")
			},
			want:   identity.ErrForbidden,
			called: false,
		},
		{
			name: "compensation may revoke the child a portal credential issued",
			call: func(s *Service, _ *revokeStore) error {
				return s.RevokeIssued(context.Background(), portal, "child")
			},
			called: true,
		},
		{
			name: "browser revoke still works",
			call: func(s *Service, _ *revokeStore) error {
				return s.Revoke(context.Background(), session, "child")
			},
			called: true,
		},
		{
			name: "a non-portal token cannot use the compensation path",
			call: func(s *Service, _ *revokeStore) error {
				return s.RevokeIssued(context.Background(), identity.Principal{Kind: identity.Team, SubjectID: "team", TokenID: "agent", Scopes: []string{authorization.FlagSubmit}}, "child")
			},
			want: identity.ErrForbidden,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &revokeStore{}
			err := tc.call(New(store), store)
			if tc.want != nil {
				require.ErrorIs(t, err, tc.want)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.called, store.called)
		})
	}
}
