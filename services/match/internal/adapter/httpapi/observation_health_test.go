package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestObservationHealthRequiresAdminAndPreservesDistinctStates(t *testing.T) {
	health := ObservationHealth{SourceReady: false, SourceReason: "archive_capacity_stale", ArchiveBytes: 10, ArchiveQuotaBytes: 100, CompressionQueued: 2}
	s := New(Dependencies{ObservationHealth: func(context.Context) (ObservationHealth, error) { return health, nil }})
	for _, p := range []identity.Principal{{Kind: identity.User, SubjectID: "contestant", Role: "contestant"}, {Kind: identity.User, SubjectID: "admin", Role: "admin"}} {
		r := httptest.NewRequest("GET", "/v1/platform/observation-health", nil).WithContext(authentication.WithPrincipal(context.Background(), p))
		w := httptest.NewRecorder()
		s.requireAdmin(s.handleObservationHealth)(w, r)
		if p.Role == "admin" {
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "archive_capacity_stale")
		} else {
			require.Equal(t, 403, w.Code)
		}
	}
}
func TestObservationHealthFailureIs503(t *testing.T) {
	s := New(Dependencies{ObservationHealth: func(context.Context) (ObservationHealth, error) { return ObservationHealth{}, context.DeadlineExceeded }})
	r := httptest.NewRequest("GET", "/v1/platform/observation-health", nil).WithContext(authentication.WithPrincipal(context.Background(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	s.requireAdmin(s.handleObservationHealth)(w, r)
	require.Equal(t, 503, w.Code)
}
