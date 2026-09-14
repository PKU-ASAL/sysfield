package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	appreset "github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/stretchr/testify/require"
)

type fakeResetter struct {
	generation int
	err        error
}

func (f *fakeResetter) Reset(context.Context, string) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	return f.generation, nil
}

func newResetServer(r resetter) *Server {
	return New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: r, Access: nil, TeamTokens: nil, MasterKey: testKey})
}

func TestResetAssignmentReturns202AndGeneration(t *testing.T) {
	srv := newResetServer(&fakeResetter{generation: 3})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/reset", "")
	require.Equal(t, http.StatusAccepted, rec.Code)

	var result resetAssignmentResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, "asg-1", result.AssignmentID)
	require.Equal(t, 3, result.Generation)
}

func TestResetAssignmentConflictReturns409(t *testing.T) {
	srv := newResetServer(&fakeResetter{err: appreset.ErrConflict})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/reset", "")
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestResetAssignmentSubnetExhaustionReturns507(t *testing.T) {
	srv := newResetServer(&fakeResetter{err: reconcile.ErrSubnetExhausted})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/reset", "")
	require.Equal(t, http.StatusInsufficientStorage, rec.Code)
}

func TestResetAssignmentInternalErrorReturns500(t *testing.T) {
	srv := newResetServer(&fakeResetter{err: context.Canceled})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/reset", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
