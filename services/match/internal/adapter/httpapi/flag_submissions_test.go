package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type historyService struct {
	absentProgress
	err error
}

func (s historyService) Submissions(_ context.Context, p identity.Principal, id, cursor string) (scoring.Submissions, error) {
	if p.SubjectID != "red" || id != "a" || cursor != "next" {
		return scoring.Submissions{}, identity.ErrForbidden
	}
	return scoring.Submissions{Items: []scoring.Submission{{ID: "1", SubmittedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Status: "incorrect"}}, CompleteSince: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}, s.err
}

func TestFlagSubmissionHistoryHTTP(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code int
	}{
		{nil, 200}, {scoring.ErrInvalidCursor, 400}, {scoring.ErrNotFound, 404}, {identity.ErrForbidden, 403}, {identity.ErrUnauthenticated, 401},
	} {
		s := &Server{scoring: historyService{err: tc.err}}
		req := httptest.NewRequest("GET", "/submissions?cursor=next", nil)
		req.SetPathValue("assignment_id", "a")
		req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{SubjectID: "red"}))
		w := httptest.NewRecorder()
		s.handleFlagSubmissions(w, req)
		require.Equal(t, tc.code, w.Code)
		if tc.code == 200 {
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			var result scoring.Submissions
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.Len(t, result.Items, 1)
			require.Equal(t, "incorrect", result.Items[0].Status)
			require.NotContains(t, w.Body.String(), "digest")
		}
	}
}
