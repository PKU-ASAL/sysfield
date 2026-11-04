package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type activationStub struct {
	principal identity.Principal
	id        string
	err       error
}

func (s *activationStub) Activate(_ context.Context, p identity.Principal, id string) error {
	s.principal = p
	s.id = id
	return s.err
}
func TestActivationHTTPDelegatesPrincipalAndMapsErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{nil, 200}, {campaign.ErrNotFound, 404}, {identity.ErrForbidden, 403}, {activate.ErrUnavailable, 409}, {errors.New("database failed"), 500}} {
		stub := &activationStub{err: tc.err}
		s := &Server{activator: stub}
		p := identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "team"}
		r := httptest.NewRequest("POST", "/v1/contestant/assignments/a/activate", nil)
		r.SetPathValue("assignment_id", "a")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.handleContestantActivate(w, r)
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, p, stub.principal)
		require.Equal(t, "a", stub.id)
		if tc.err == nil {
			require.JSONEq(t, `{"activated":"a"}`, w.Body.String())
		}
	}
}
