// Package credentials owns opaque API credentials, independently of HTTP.
package credentials

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"time"
)

var ErrInvalid = identity.ErrUnauthenticated
var ErrInvalidRequest = errors.New("invalid credential request")
var ErrNotReady = errors.New("assignment is not active and ready")

type Token struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Principal identity.Principal `json:"principal"`
	ExpiresAt time.Time          `json:"expires_at"`
	CreatedAt time.Time          `json:"created_at"`
	RevokedAt *time.Time         `json:"revoked_at,omitempty"`
}
type Repository interface {
	Create(context.Context, identity.Principal, Token, string) error
	Authenticate(context.Context, string) (identity.Principal, error)
	List(context.Context, identity.Principal, string) ([]Token, error)
	Revoke(context.Context, identity.Principal, string) error
}
type Service struct{ store Repository }

func New(store Repository) *Service { return &Service{store: store} }
func Hash(raw string) string        { h := sha256.Sum256([]byte(raw)); return hex.EncodeToString(h[:]) }
func (s *Service) Issue(ctx context.Context, issuer identity.Principal, t Token) (Token, string, error) {
	if issuer.SubjectID == "" {
		return Token{}, "", identity.ErrUnauthenticated
	}
	if issuer.ScopeCampaignID != "" && (t.Principal.Kind == identity.Service || t.Principal.Bounds.CampaignID != issuer.ScopeCampaignID || t.Principal.Bounds.TeamID != issuer.ScopeTeamID) {
		return Token{}, "", identity.ErrForbidden
	}
	if issuer.TokenID != "" {
		return Token{}, "", identity.ErrForbidden
	}
	if t.Name == "" || len(t.Name) > 80 || !t.ExpiresAt.After(time.Now()) || t.ExpiresAt.After(time.Now().Add(30*24*time.Hour)) || len(t.Principal.Scopes) == 0 {
		return Token{}, "", ErrInvalidRequest
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Token{}, "", err
	}
	secret := "cf_" + base64.RawURLEncoding.EncodeToString(raw[:])
	t.ID = Hash(secret)[:24]
	t.CreatedAt = time.Now().UTC()
	t.Principal.TokenID = t.ID
	if err := s.store.Create(ctx, issuer, t, Hash(secret)); err != nil {
		return Token{}, "", err
	}
	return t, secret, nil
}
func (s *Service) Authenticate(ctx context.Context, raw string) (identity.Principal, error) {
	if len(raw) != 46 || raw[:3] != "cf_" {
		return identity.Principal{}, ErrInvalid
	}
	return s.store.Authenticate(ctx, Hash(raw))
}
func (s *Service) List(ctx context.Context, p identity.Principal, assignment string) ([]Token, error) {
	if p.SubjectID == "" || p.TokenID != "" {
		return nil, identity.ErrForbidden
	}
	return s.store.List(ctx, p, assignment)
}
func (s *Service) Revoke(ctx context.Context, p identity.Principal, id string) error {
	if p.SubjectID == "" || p.TokenID != "" {
		return identity.ErrForbidden
	}
	return s.store.Revoke(ctx, p, id)
}
