package environmentcontrol

import (
	"context"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type storeStub struct{ calls int }

func (s *storeStub) ControlEnvironment(_ context.Context, in Request, _ identity.Principal) (Result, error) {
	s.calls++
	return Result{AssignmentID: in.AssignmentID, Accepted: true}, nil
}
func TestControlRejectsTokensAndInvalidRequests(t *testing.T) {
	st := &storeStub{}
	s := New(st, coordination.NewKeyed())
	p := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}
	in := Request{AssignmentID: "a", Operation: "pause", Key: "key", Reason: "reason", Version: 1}
	_, err := s.Control(t.Context(), in, p)
	require.NoError(t, err)
	token := p
	token.TokenID = "credential"
	_, err = s.Control(t.Context(), in, token)
	require.ErrorIs(t, err, identity.ErrForbidden)
	for _, mutate := range []func(*Request){func(r *Request) { r.Reason = " " }, func(r *Request) { r.Key = "" }, func(r *Request) { r.Operation = "destroy-all" }, func(r *Request) { r.Version = 0 }, func(r *Request) { r.Generation = -1 }} {
		bad := in
		mutate(&bad)
		_, err = s.Control(t.Context(), bad, p)
		require.ErrorIs(t, err, ErrInvalid)
	}
	require.Equal(t, 1, st.calls)
}

func TestMissingCoordinationScopeMapsToNotFound(t *testing.T) {
	st := &storeStub{}
	coordinator := coordination.Func(func(context.Context, string, func(context.Context) error) error { return campaign.ErrNotFound })
	service := New(st, coordinator)
	_, err := service.Control(t.Context(), Request{AssignmentID: "missing", Operation: "pause", Key: "key", Reason: "test", Version: 1}, identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"})
	require.ErrorIs(t, err, ErrNotFound)
	require.Zero(t, st.calls)
}
