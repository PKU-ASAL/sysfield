package main

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeDevice records every UAPI payload it is handed so tests can assert the
// exact configuration the handlers build, without a TUN device or privilege.
type fakeDevice struct {
	mu      sync.Mutex
	configs []string
	setErr  error
}

func (f *fakeDevice) IpcSetOperation(r io.Reader) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.setErr != nil {
		return f.setErr
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.configs = append(f.configs, string(b))
	return nil
}

func (f *fakeDevice) Up() error { return nil }
func (f *fakeDevice) Close()    {}

func (f *fakeDevice) last() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.configs) == 0 {
		return ""
	}
	return f.configs[len(f.configs)-1]
}

func testServer() (*server, *fakeDevice, *peerStore) {
	dev := &fakeDevice{}
	store := newPeerStore()
	srv := newServer(identity{privateKeyHex: "00", publicKeyB64: "pub"}, "10.0.0.1:51820", testControlToken, dev, store)
	return srv, dev, store
}

func pubKey(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 32)
	raw[31] = 0x01
	return base64.StdEncoding.EncodeToString(raw)
}

func TestHandleHealth(t *testing.T) {
	srv, _, _ := testServer()

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodGet, "/health", nil)
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
}

func TestHandleInfo(t *testing.T) {
	srv, _, _ := testServer()

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodGet, "/v2/info", nil)
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	var got infoResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, "pub", got.PublicKey)
	require.Equal(t, "10.0.0.1:51820", got.Endpoint)
}

func TestHandleRegisterPeer(t *testing.T) {
	srv, dev, store := testServer()
	key := pubKey(t)

	body, err := json.Marshal(registerPeerRequest{
		PublicKey:        key,
		AllowedIPs:       []string{"100.64.0.2/32"},
		TunnelIP:         "100.64.0.2",
		DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour),
	})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	require.Contains(t, dev.last(), "allowed_ip=100.64.0.2/32")

	got, ok := store.get(key)
	require.True(t, ok)
	require.Equal(t, []string{"100.64.0.2/32"}, got.AllowedIPs)
	require.Equal(t, "100.64.0.2", got.TunnelIP)
}

func TestHandleRegisterPeerFeedsHexPublicKey(t *testing.T) {
	srv, dev, _ := testServer()
	raw := make([]byte, 32)
	raw[0] = 0xAB
	key := base64.StdEncoding.EncodeToString(raw)

	body, err := json.Marshal(registerPeerRequest{PublicKey: key, AllowedIPs: []string{"100.64.0.2/32"}, TunnelIP: "100.64.0.2", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusAccepted, rec.Code)
	// UAPI expects the public key in hex, not the base64 form from the wire.
	require.Contains(t, dev.last(), "public_key="+hex.EncodeToString(raw)+"\n")
}

func TestHandleRegisterPeerRejectsBadPublicKey(t *testing.T) {
	srv, _, _ := testServer()
	body := []byte(`{"public_key":"not-base64","allowed_ips":["10.200.1.0/24"],"tunnel_ip":"100.64.0.2"}`)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", strings.NewReader(string(body)))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHandleRegisterPeerRejectsMissingPublicKey(t *testing.T) {
	srv, _, _ := testServer()
	body := []byte(`{"allowed_ips":["10.200.1.0/24"]}`)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", strings.NewReader(string(body)))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHandleRegisterPeerRejectsBadAllowedIP(t *testing.T) {
	srv, _, _ := testServer()
	body, err := json.Marshal(registerPeerRequest{PublicKey: pubKey(t), AllowedIPs: []string{"not-a-cidr"}})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHandleRegisterPeerRejectsBadTunnelIP(t *testing.T) {
	srv, _, _ := testServer()
	body, err := json.Marshal(registerPeerRequest{PublicKey: pubKey(t), AllowedIPs: []string{"100.64.0.2/32"}, TunnelIP: "not-an-ip"})
	require.NoError(t, err)

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodPost, "/v2/peers", bytes.NewReader(body))
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestHandleDeregisterPeer(t *testing.T) {
	srv, dev, store := testServer()
	key := pubKey(t)
	store.upsert(peer{PublicKey: key})

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodDelete, "/v2/peers/"+url.PathEscape(key), nil)
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Contains(t, dev.last(), "remove=true")
	_, ok := store.get(key)
	require.False(t, ok)
}

func TestHandleDeregisterPeerIdempotent(t *testing.T) {
	srv, _, _ := testServer()
	key := pubKey(t)

	for i := 0; i < 2; i++ {
		rec := httptest.NewRecorder()
		req := authorizedRequest(http.MethodDelete, "/v2/peers/"+url.PathEscape(key), nil)
		srv.ServeHTTP(rec, req)
		require.Equal(t, http.StatusNoContent, rec.Code)
	}
}

// TestHandleDeregisterPeerWithSlashInKey pins the one routing subtlety of this
// endpoint: WireGuard base64 keys can contain '/', which the control plane
// escapes with url.PathEscape; PathValue must hand back the unescaped key.
func TestHandleDeregisterPeerWithSlashInKey(t *testing.T) {
	srv, dev, _ := testServer()
	raw := make([]byte, 32)
	raw[0] = 0xFF // first base64 character is "/"
	key := base64.StdEncoding.EncodeToString(raw)
	require.True(t, strings.Contains(key, "/"))

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodDelete, "/v2/peers/"+url.PathEscape(key), nil)
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusNoContent, rec.Code)
	require.Contains(t, dev.last(), "public_key="+hex.EncodeToString(raw)+"\n")
}

func TestHandleDeregisterPeerRejectsBadKey(t *testing.T) {
	srv, _, _ := testServer()

	rec := httptest.NewRecorder()
	req := authorizedRequest(http.MethodDelete, "/v2/peers/not-base64", nil)
	srv.ServeHTTP(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func authorizedRequest(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Header.Set("Authorization", "Bearer "+testControlToken)
	return r
}
