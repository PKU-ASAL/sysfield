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
