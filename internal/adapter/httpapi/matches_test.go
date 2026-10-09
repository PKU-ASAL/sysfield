package httpapi

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

type matchReaderStub struct {
	err   error
	calls int
}

func (s *matchReaderStub) ListMatches(context.Context, string) ([]campaign.Match, error) {
	s.calls++
	return []campaign.Match{}, s.err
}
func TestMatchReadIsAdminOnlyAndFailureIsNotEmpty(t *testing.T) {
	for _, admin := range []bool{false, true} {
		reader := &matchReaderStub{}
		s := &Server{matches: reader}
		p := identity.Principal{Kind: identity.User, SubjectID: "user"}
		if admin {
			p.Role = "admin"
		}
		r := httptest.NewRequest("GET", "/v1/campaigns/c/matches", nil)
		r.SetPathValue("campaign_id", "c")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.requireAdmin(s.handleListMatches)(w, r)
		if !admin {
			require.Equal(t, 403, w.Code)
			require.Zero(t, reader.calls)
			continue
		}
		require.Equal(t, 200, w.Code)
		require.JSONEq(t, `{"matches":[]}`, w.Body.String())
		reader.err = errors.New("database offline")
		w = httptest.NewRecorder()
		s.requireAdmin(s.handleListMatches)(w, r)
		require.Equal(t, 503, w.Code)
	}
}
