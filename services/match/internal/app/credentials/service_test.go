package credentials

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"testing"
	"time"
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
