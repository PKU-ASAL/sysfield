package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type observationWriterStub struct{ calls int }

func (s *observationWriterStub) RegisterObservation(context.Context, string) (string, error) {
	s.calls++
	return "match-group-test", nil
}
func TestObservationRegistrationRequiresDedicatedWriter(t *testing.T) {
	store := &observationWriterStub{}
	s := New(Dependencies{ObservationWriter: store})
	for _, p := range []identity.Principal{
		{Kind: identity.User, SubjectID: "admin", Role: "super_admin"},
		{Kind: identity.Service, SubjectID: "samplers", TokenID: "internal:samplers", Scopes: []string{"scenario:read"}},
		{Kind: identity.Service, SubjectID: "observations", TokenID: "internal:observations", Scopes: []string{"observations:write"}},
	} {
		req := httptest.NewRequest("POST", "/v1/observations/references", strings.NewReader("{\"topology\":\"cf-test-g0\"}"))
		req = req.WithContext(authentication.WithPrincipal(req.Context(), p))
		w := httptest.NewRecorder()
		s.handleRegisterObservation(w, req)
		if p.SubjectID == "observations" {
			require.Equal(t, 200, w.Code)
		} else {
			require.Equal(t, 403, w.Code)
		}
	}
	require.Equal(t, 1, store.calls)
}
