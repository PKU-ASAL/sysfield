package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// The control plane replays every valid grant on a timer, so an unchanged
// request must reach the device exactly once and leave the store entry intact.
func TestRepeatedRegistrationPreservesLiveDeviceState(t *testing.T) {
	srv, dev, store := testServer()
	key := pubKey(t)
	body, err := json.Marshal(map[string]any{"public_key": key, "allowed_ips": []string{"100.64.0.2/32"}, "tunnel_ip": "100.64.0.2", "destination_cidrs": []string{"10.204.1.0/24"}, "expires_at": time.Now().Add(time.Hour)})
	require.NoError(t, err)

	for i := 0; i < 3; i++ {
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body)))
		require.Equal(t, http.StatusAccepted, res.Code)
	}

	require.Len(t, dev.configs, 1, "a replayed grant must not flap a live peer's policy or device")
	_, registered := store.get(key)
	require.True(t, registered, "a replayed grant must not drop the peer's authorization")
}

// The shortcut above must stay narrow: any field the filter reads still
// reconfigures the peer.
func TestChangedDestinationsReconfigurePeer(t *testing.T) {
	srv, dev, store := testServer()
	key := pubKey(t)
	require.Equal(t, http.StatusAccepted, registerAccess(t, srv, key, "100.64.0.2", []string{"10.204.1.0/24"}).Code)

	res := registerAccess(t, srv, key, "100.64.0.2", []string{"10.204.2.0/24"})
	require.Equal(t, http.StatusAccepted, res.Code)

	require.Len(t, dev.configs, 2, "a changed authorization must reach the device")
	current, _ := store.get(key)
	require.Equal(t, []string{"10.204.2.0/24"}, current.DestinationCIDRs)
}

func TestDeleteBeforeDelayedRegisterKeepsPeerRevoked(t *testing.T) {
	srv, _, _ := testServer()
	key := pubKey(t)
	res := httptest.NewRecorder()
	srv.ServeHTTP(res, authorizedRequest(http.MethodDelete, "/v2/peers/"+url.PathEscape(key), nil))
	require.Equal(t, http.StatusNoContent, res.Code)
	require.Equal(t, http.StatusConflict, registerAccess(t, srv, key, "100.64.0.2", []string{"10.204.1.0/24"}).Code)
}

func registerAccess(t *testing.T, srv *server, key, ip string, destinations []string) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{"public_key": key, "allowed_ips": []string{ip + "/32"}, "tunnel_ip": ip, "destination_cidrs": destinations, "expires_at": time.Now().Add(time.Hour)})
	require.NoError(t, err)
	res := httptest.NewRecorder()
	srv.ServeHTTP(res, authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body)))
	return res
}

func TestRegisterRejectsAddressCollisionWithoutChangingDevice(t *testing.T) {
	srv, dev, _ := testServer()
	require.Equal(t, http.StatusAccepted, registerAccess(t, srv, pubKey(t), "100.64.0.2", []string{"10.204.1.0/24"}).Code)
	before := dev.last()
	raw := make([]byte, 32)
	raw[0] = 2
	other := base64.StdEncoding.EncodeToString(raw)
	require.Equal(t, http.StatusConflict, registerAccess(t, srv, other, "100.64.0.2", []string{"10.204.2.0/24"}).Code)
	require.Equal(t, before, dev.last())
}

func TestRegisterRequiresBoundedDestinations(t *testing.T) {
	for _, destinations := range [][]string{nil, {}, {"0.0.0.0/0"}, {"172.17.0.0/16"}, {"::/0"}} {
		srv, dev, _ := testServer()
		res := registerAccess(t, srv, pubKey(t), "100.64.0.2", destinations)
		require.Equal(t, http.StatusBadRequest, res.Code)
		require.Empty(t, dev.last())
	}
}
