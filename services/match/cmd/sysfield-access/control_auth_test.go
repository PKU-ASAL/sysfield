package main

import (
	"bytes"
	"encoding/json"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	wgclient "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/wireguard"
)

const testControlToken = "test-only-wireguard-control-token-0123456789"

func TestControlClientRoundTrip(t *testing.T) {
	srv, dev, store := testServer()
	httpServer := httptest.NewServer(srv)
	t.Cleanup(httpServer.Close)
	client := wgclient.New(httpServer.URL, httpServer.Client(), testControlToken)
	key, endpoint, err := client.Info(t.Context())
	require.NoError(t, err)
	require.Equal(t, "pub", key)
	require.Equal(t, "10.0.0.1:51820", endpoint)
	peerKey := pubKey(t)
	require.NoError(t, client.RegisterPeer(t.Context(), coreaccess.PeerAccess{PublicKey: peerKey, TunnelIP: "100.64.0.77", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)}))
	_, exists := store.get(peerKey)
	require.True(t, exists)
	before := dev.last()
	wrong := wgclient.New(httpServer.URL, httpServer.Client(), strings.Repeat("x", 40))
	require.Error(t, wrong.DeregisterPeer(t.Context(), peerKey))
	require.Equal(t, before, dev.last())
	_, exists = store.get(peerKey)
	require.True(t, exists)
	require.NoError(t, client.DeregisterPeer(t.Context(), peerKey))
	_, exists = store.get(peerKey)
	require.False(t, exists)
}

func TestControlAPIRejectsUnauthenticatedMutations(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		for _, headers := range [][]string{nil, {"Bearer wrong"}, {"Basic " + testControlToken}, {"Bearer " + testControlToken, "Bearer " + testControlToken}} {
			t.Run(method+strings.Join(headers, ","), func(t *testing.T) {
				srv, dev, _ := testServer()
				body, _ := json.Marshal(registerPeerRequest{PublicKey: pubKey(t), AllowedIPs: []string{"100.64.0.77/32"}, TunnelIP: "100.64.0.77"})
				path := "/v2/peers"
				if method == http.MethodDelete {
					path += "/" + pubKey(t)
				}
				req := httptest.NewRequest(method, path, bytes.NewReader(body))
				for _, h := range headers {
					req.Header.Add("Authorization", h)
				}
				res := httptest.NewRecorder()
				srv.ServeHTTP(res, req)
				require.Equal(t, http.StatusUnauthorized, res.Code)
				require.Empty(t, dev.last())
				require.NotContains(t, res.Body.String(), testControlToken)
			})
		}
	}
}

func TestControlAPIHealthRemainsPublicAndInfoRequiresAuthentication(t *testing.T) {
	srv, _, _ := testServer()
	for path, want := range map[string]int{"/health": 200, "/v2/info": 401} {
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, want, res.Code)
	}
}

func TestControlConfigRejectsMissingOrWeakToken(t *testing.T) {
	t.Setenv("SYSFIELD_WG_ENDPOINT", "127.0.0.1:39820")
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	for _, token := range []string{"", "short", strings.Repeat("x", 31), strings.Repeat("x", 32) + "\nheader"} {
		t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", token)
		_, err := loadConfig()
		require.Error(t, err)
	}
}
