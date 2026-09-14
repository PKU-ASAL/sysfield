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
// ids it was handed and returns a fixed grant (or error), so a handler test
// never touches a database, the sysbox observer, or a real data plane.
type fakeAccess struct {
	grant        appaccess.Grant
	grantErr     error
	revokeErr    error
	gotGrantID   string
	gotRevokeIDs []string
}

func (f *fakeAccess) GrantAccess(_ context.Context, assignmentID string) (appaccess.Grant, error) {
	f.gotGrantID = assignmentID
	if f.grantErr != nil {
		return appaccess.Grant{}, f.grantErr
	}
	return f.grant, nil
}

func (f *fakeAccess) RevokeAccess(_ context.Context, assignmentID string) error {
	f.gotRevokeIDs = append(f.gotRevokeIDs, assignmentID)
	return f.revokeErr
}

func newAccessServer(a accessUseCase) *Server {
	return New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: a, TeamTokens: nil, MasterKey: nil})
}

func TestGrantAccessReturns201WithCredential(t *testing.T) {
	access := &fakeAccess{grant: appaccess.Grant{
		CampaignID: "l1",
		TeamID:     "team-a",
		Profile: coreaccess.Profile{
			PeerPublicKey:  "pub-key",
			PeerPrivateKey: "priv-key",
			AllowedIPs:     []string{"10.0.1.0/24"},
			TunnelIP:       "100.64.0.7",
		},
		ServerPublicKey: "server-pub-key",
		Endpoint:        "10.0.0.1:51820",
		WireGuardConfig: "[Interface]\nPrivateKey = priv-key\n",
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
	require.Equal(t, "server-pub-key", credential.ServerPublicKey)
	require.Equal(t, "10.0.0.1:51820", credential.Endpoint)
	require.Equal(t, "[Interface]\nPrivateKey = priv-key\n", credential.WireGuardConfig)
	require.NotContains(t, rec.Body.String(), `"contestant_token"`)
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
