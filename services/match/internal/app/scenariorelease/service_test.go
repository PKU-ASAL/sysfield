package scenariorelease

import (
	"context"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	policy "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/stretchr/testify/require"
)

type releaseStore struct{ calls int }

func (s *releaseStore) ChangeRelease(context.Context, Request, identity.Principal) (Result, error) {
	s.calls++
	return Result{Version: 2, Accepted: true}, nil
}
func TestReleaseValidationAndAuthorizationBeforePersistence(t *testing.T) {
	valid := Request{CampaignID: "campaign", Key: "request", Reason: "phase change", ExpectedVersion: 1, RevisionIDs: []string{"a"}, Mode: policy.ForceClosed}
	admin := identity.Principal{Kind: identity.User, Role: "admin", SubjectID: "admin"}
	for _, tc := range []struct {
		name string
		edit func(*Request, *identity.Principal)
	}{
		{"blank reason", func(r *Request, p *identity.Principal) { r.Reason = "  " }},
		{"missing version", func(r *Request, p *identity.Principal) { r.ExpectedVersion = 0 }},
		{"empty targets", func(r *Request, p *identity.Principal) { r.RevisionIDs = nil }},
		{"duplicate target", func(r *Request, p *identity.Principal) { r.RevisionIDs = []string{"a", "a"} }},
		{"unknown mode", func(r *Request, p *identity.Principal) { r.Mode = "open" }},
		{"mixed contract", func(r *Request, p *identity.Principal) { r.Scenarios = []policy.Scenario{{RevisionID: "a"}} }},
		{"API credential", func(r *Request, p *identity.Principal) { p.TokenID = "agent" }},
		{"nonadmin", func(r *Request, p *identity.Principal) { p.Role = "contestant" }},
		{"service", func(r *Request, p *identity.Principal) { p.Kind = identity.Service }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, p := valid, admin
			tc.edit(&r, &p)
			s := &releaseStore{}
			_, err := New(s, coordination.NewResources()).Change(t.Context(), r, p)
			require.Error(t, err)
			require.Zero(t, s.calls)
		})
	}
	s := &releaseStore{}
	out, err := New(s, coordination.NewResources()).Change(t.Context(), valid, admin)
	require.NoError(t, err)
	require.Equal(t, 1, s.calls)
	require.True(t, out.Accepted)
}
