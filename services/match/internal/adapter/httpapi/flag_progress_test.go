package httpapi

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"net/http/httptest"
	"testing"
)

type absentProgress struct{}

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
