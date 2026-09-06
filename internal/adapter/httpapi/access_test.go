package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/stretchr/testify/require"
)

// fakeAccess is an in-memory stand-in for the access use case. It records the
// ids it was handed and returns a fixed profile (or error), so a handler test
// never touches a database or the sysbox observer.
type fakeAccess struct {
	profile      coreaccess.Profile
	grantErr     error
	revokeErr    error
	gotGrantID   string
	gotRevokeIDs []string
}

func (f *fakeAccess) GrantAccess(_ context.Context, assignmentID string) (coreaccess.Profile, error) {
	f.gotGrantID = assignmentID
	if f.grantErr != nil {
		return coreaccess.Profile{}, f.grantErr
	}
	return f.profile, nil
}

func (f *fakeAccess) RevokeAccess(_ context.Context, assignmentID string) error {
	f.gotRevokeIDs = append(f.gotRevokeIDs, assignmentID)
	return f.revokeErr
}

func newAccessServer(a accessUseCase) *Server {
	return New(&fakeStore{}, &fakeObserver{}, nil, nil, nil, a, nil)
}

func TestGrantAccessReturns201WithCredential(t *testing.T) {
	access := &fakeAccess{profile: coreaccess.Profile{
		PeerPublicKey:  "pub-key",
		PeerPrivateKey: "priv-key",
		AllowedIPs:     []string{"10.0.1.0/24"},
		TunnelIP:       "100.64.0.7",
	}}
	srv := newAccessServer(access)

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusCreated, rec.Code)

	var credential accessCredential
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &credential))
	require.Equal(t, "asg-1", credential.AssignmentID)
	require.Equal(t, "pub-key", credential.PeerID)
	require.Equal(t, "priv-key", credential.PrivateKey)
	require.Equal(t, []string{"10.0.1.0/24"}, credential.AllowedIPs)
	require.Equal(t, "100.64.0.7", credential.TunnelIP)
	require.Equal(t, "asg-1", access.gotGrantID)
}

func TestGrantAccessNotReadyReturns409(t *testing.T) {
	srv := newAccessServer(&fakeAccess{grantErr: appaccess.ErrNotReady})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestGrantAccessWindowClosedReturns409(t *testing.T) {
	srv := newAccessServer(&fakeAccess{grantErr: appaccess.ErrWindowClosed})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestGrantAccessNotFoundReturns404(t *testing.T) {
	srv := newAccessServer(&fakeAccess{grantErr: appaccess.ErrNotFound})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/missing/access", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGrantAccessInternalErrorReturns500(t *testing.T) {
	srv := newAccessServer(&fakeAccess{grantErr: context.Canceled})

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestRevokeAccessReturns204(t *testing.T) {
	access := &fakeAccess{}
	srv := newAccessServer(access)

	rec := doRequest(t, srv, http.MethodDelete, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Equal(t, []string{"asg-1"}, access.gotRevokeIDs)
}

func TestRevokeAccessInternalErrorReturns500(t *testing.T) {
	srv := newAccessServer(&fakeAccess{revokeErr: context.Canceled})

	rec := doRequest(t, srv, http.MethodDelete, "/v1/assignments/asg-1/access", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}
