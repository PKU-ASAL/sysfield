package credentials

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"strings"
	"time"
)

// ManagedService exposes metadata only, never hashes or source-login identifiers.
type ManagedService struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	SubjectID  string     `json:"subject_id"`
	CampaignID string     `json:"campaign_id"`
	IssuerID   string     `json:"issuer_id"`
	Scopes     []string   `json:"scopes"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Status     string     `json:"status"`
}
type ServiceFilter struct {
	CampaignID, After string
	Limit             int
}
type ServicePage struct {
	Credentials []ManagedService `json:"credentials"`
	Next        string           `json:"next,omitempty"`
}
type ServiceManager interface {
	ListManagedServices(context.Context, identity.Principal, ServiceFilter) (ServicePage, error)
	RevokeManagedService(context.Context, identity.Principal, string, string) error
}

func (s *Service) ListServices(ctx context.Context, p identity.Principal, f ServiceFilter) (ServicePage, error) {
	if !p.IsAdmin() || p.TokenID != "" {
		return ServicePage{}, identity.ErrForbidden
	}
	if f.Limit == 0 {
		f.Limit = 50
	}
	if f.Limit < 1 || f.Limit > 100 || len(f.After) > 128 {
		return ServicePage{}, ErrInvalidRequest
	}
	m, ok := s.store.(ServiceManager)
	if !ok {
		return ServicePage{}, ErrInvalidRequest
	}
	return m.ListManagedServices(ctx, p, f)
}
func (s *Service) RevokeService(ctx context.Context, p identity.Principal, id, reason string) error {
	if !p.IsAdmin() || p.TokenID != "" {
		return identity.ErrForbidden
	}
	if id == "" || strings.TrimSpace(reason) == "" || len(reason) > 500 {
		return ErrInvalidRequest
	}
	m, ok := s.store.(ServiceManager)
	if !ok {
		return ErrInvalidRequest
	}
	return m.RevokeManagedService(ctx, p, id, reason)
}
