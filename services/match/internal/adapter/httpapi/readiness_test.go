package httpapi

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadinessUnavailableWithoutProbe(t *testing.T) {
	s := New(Dependencies{})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/ready", nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}

func TestInstanceIdentityRequiresAuthentication(t *testing.T) {
	s := New(Dependencies{})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/v1/platform/instance", nil))
	require.Equal(t, http.StatusUnauthorized, w.Code)
}

// The probe must fail closed and never reveal database connection errors.
func TestReadinessReflectsProbeWithoutLeakingErrors(t *testing.T) {
	for _, err := range []error{nil, errors.New("password=do-not-leak")} {
		s := New(Dependencies{Readiness: func(context.Context) error { return err }})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/ready", nil))
		expected := http.StatusOK
		if err != nil {
			expected = http.StatusServiceUnavailable
		}
		require.Equal(t, expected, w.Code)
		require.NotContains(t, w.Body.String(), "do-not-leak")
	}
}

func TestInstanceIdentityRejectsScopedServiceInventory(t *testing.T) {
	s := New(Dependencies{InstanceID: "owned", RuntimeID: "fixture-container"})
	for _, p := range []identity.Principal{
		{Kind: identity.Service, SubjectID: "e2e-runner", TokenID: "t", Scopes: []string{"e2e:run"}},
		{Kind: identity.User, SubjectID: "admin", Role: "super_admin"},
	} {
		req := httptest.NewRequest("GET", "/v1/platform/instance", nil)
		req = req.WithContext(authentication.WithPrincipal(req.Context(), p))
		w := httptest.NewRecorder()
		s.requireSuperAdmin(s.handleInstance)(w, req)
		if p.TokenID != "" {
			require.Equal(t, 403, w.Code)
		} else {
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "owned")
		}
	}
}
