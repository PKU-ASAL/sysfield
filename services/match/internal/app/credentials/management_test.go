package credentials

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"testing"
)

type managementStore struct {
	memoryStore
	calls int
}

func (m *managementStore) ListManagedServices(context.Context, identity.Principal, ServiceFilter) (ServicePage, error) {
	m.calls++
	return ServicePage{Credentials: []ManagedService{}}, nil
}
func (m *managementStore) RevokeManagedService(context.Context, identity.Principal, string, string) error {
	m.calls++
	return nil
}
func TestManagementRequiresBrowserAdminAndBoundedInput(t *testing.T) {
	for _, p := range []identity.Principal{{}, {Kind: identity.Team, SubjectID: "team"}, {Kind: identity.User, SubjectID: "u", Role: "admin", TokenID: "token"}, {Kind: identity.User, SubjectID: "u", Role: "admin", ScopeCampaignID: "c"}} {
		m := &managementStore{}
		s := New(m)
		if _, err := s.ListServices(t.Context(), p, ServiceFilter{}); err == nil {
			t.Fatal("unauthorized list")
		}
		if err := s.RevokeService(t.Context(), p, "id", "reason"); err == nil {
			t.Fatal("unauthorized revoke")
		}
		if m.calls != 0 {
			t.Fatal("unauthorized repository call")
		}
	}
	p := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}
	m := &managementStore{}
	s := New(m)
	if _, err := s.ListServices(t.Context(), p, ServiceFilter{Limit: 101}); err == nil {
		t.Fatal("unbounded list")
	}
	if err := s.RevokeService(t.Context(), p, "id", "  "); err == nil {
		t.Fatal("blank reason")
	}
	if m.calls != 0 {
		t.Fatal("invalid input reached repository")
	}
	if _, err := s.ListServices(t.Context(), p, ServiceFilter{CampaignID: "c"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeService(t.Context(), p, "id", "rotate"); err != nil {
		t.Fatal(err)
	}
	if m.calls != 2 {
		t.Fatal(m.calls)
	}
}
