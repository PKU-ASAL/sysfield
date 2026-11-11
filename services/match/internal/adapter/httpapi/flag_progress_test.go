package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http/httptest"
	"testing"
)

type absentProgress struct{}

func (absentProgress) Submissions(context.Context, identity.Principal, string, string) (scoring.Submissions, error) {
	return scoring.Submissions{}, scoring.ErrNotFound
}
func (absentProgress) AdminSubmissions(context.Context, identity.Principal, string, string) (scoring.AdminSubmissions, error) {
	return scoring.AdminSubmissions{}, scoring.ErrNotFound
}

func (absentProgress) Submit(context.Context, identity.Principal, string, string) (scoring.Result, error) {
	return scoring.Result{}, nil
}
func (absentProgress) Progress(context.Context, identity.Principal, string) (scoring.Progress, error) {
	return scoring.Progress{}, scoring.ErrNotFound
}
func TestMissingProgressIsNotExpiredSession(t *testing.T) {
	s := &Server{scoring: absentProgress{}}
	w := httptest.NewRecorder()
	s.handleFlagProgress(w, httptest.NewRequest("GET", "/progress", nil))
	if w.Code != 404 {
		t.Fatalf("got %d", w.Code)
	}
}
