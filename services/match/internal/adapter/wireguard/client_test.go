package wireguard

import (
	"encoding/json"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// dataplaneHandler is a scripted stand-in for the sysfield-access HTTP API. Each
// field controls one endpoint's behaviour, and it records the last request each
// endpoint saw so tests can assert the client's wire shape and path escaping.
type dataplaneHandler struct {
	infoPublicKey string
	infoEndpoint  string
	infoStatus    int

	registerStatus int

	deregisterStatus int

	lastPath      string
	lastEscaped   string
	lastMethod    string
	lastBody      registerPeerRequest
	sawRegister   bool
	sawDeregister bool
}

func (h *dataplaneHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.lastPath = r.URL.Path
	h.lastEscaped = r.URL.EscapedPath()
	h.lastMethod = r.Method
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v2/info":
		status := h.infoStatus
		if status == 0 {
			status = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(infoResponse{PublicKey: h.infoPublicKey, Endpoint: h.infoEndpoint})
	case r.Method == http.MethodPost && r.URL.Path == "/v2/peers":
		h.sawRegister = true
		if err := json.NewDecoder(r.Body).Decode(&h.lastBody); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		status := h.registerStatus
		if status == 0 {
			status = http.StatusAccepted
		}
		w.WriteHeader(status)
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v2/peers/"):
		h.sawDeregister = true
		status := h.deregisterStatus
		if status == 0 {
			status = http.StatusNoContent
		}
		w.WriteHeader(status)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestInfoReturnsPublicKeyAndEndpoint(t *testing.T) {
	h := &dataplaneHandler{infoPublicKey: "server-pub", infoEndpoint: "10.0.0.1:51820"}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	pub, endpoint, err := client.Info(t.Context())
	require.NoError(t, err)
	require.Equal(t, "server-pub", pub)
	require.Equal(t, "10.0.0.1:51820", endpoint)
}

func TestControlTokenIsNotForwardedThroughRedirect(t *testing.T) {
	forwarded := false
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = true
		_ = json.NewEncoder(w).Encode(infoResponse{PublicKey: "unexpected", Endpoint: "unexpected"})
	}))
	t.Cleanup(destination.Close)
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(source.Close)
	client := New(source.URL, source.Client(), "test-only-wireguard-control-token-0123456789")
	_, _, err := client.Info(t.Context())
	require.Error(t, err)
	require.False(t, forwarded, "a service credential must stay at its configured endpoint")
}

func TestInfoPropagatesUnexpectedStatus(t *testing.T) {
	h := &dataplaneHandler{infoStatus: http.StatusInternalServerError}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	_, _, err := client.Info(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "info")
}

func TestInfoPropagatesNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	srv.Close() // nothing is listening any more

	_, _, err := client.Info(t.Context())
	require.Error(t, err)
}

func TestRegisterPeerSendsWireShapeAndAccepts202(t *testing.T) {
	h := &dataplaneHandler{}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	err := client.RegisterPeer(t.Context(), coreaccess.PeerAccess{PublicKey: "peer-pub", TunnelIP: "100.64.0.7", DestinationCIDRs: []string{"10.204.1.0/24"}, ExpiresAt: time.Now().Add(time.Hour)})
	require.NoError(t, err)

	require.True(t, h.sawRegister)
	require.Equal(t, "peer-pub", h.lastBody.PublicKey)
	require.Equal(t, []string{"100.64.0.7/32"}, h.lastBody.AllowedIPs)
	require.Equal(t, "100.64.0.7", h.lastBody.TunnelIP)
}

func TestRegisterPeerPropagatesUnexpectedStatus(t *testing.T) {
	h := &dataplaneHandler{registerStatus: http.StatusBadRequest}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	err := client.RegisterPeer(t.Context(), coreaccess.PeerAccess{PublicKey: "peer-pub"})
	require.Error(t, err)
	require.Contains(t, err.Error(), "register peer")
}

func TestDeregisterPeerAccepts204(t *testing.T) {
	h := &dataplaneHandler{}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	require.NoError(t, client.DeregisterPeer(t.Context(), "peer-pub"))
	require.Equal(t, "/v2/peers/peer-pub", h.lastPath)
}

func TestDeregisterPeerRejects404WithoutDeletionAcknowledgement(t *testing.T) {
	h := &dataplaneHandler{deregisterStatus: http.StatusNotFound}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	require.Error(t, client.DeregisterPeer(t.Context(), "peer-pub"),
		"an unknown protocol route is not a deletion acknowledgement")
}

func TestDeregisterPeerPropagatesUnexpectedStatus(t *testing.T) {
	h := &dataplaneHandler{deregisterStatus: http.StatusInternalServerError}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	err := client.DeregisterPeer(t.Context(), "peer-pub")
	require.Error(t, err)
	require.Contains(t, err.Error(), "deregister peer")
}

// TestDeregisterPeerEscapesBase64Key pins the one path-routing subtlety of the
// DELETE endpoint: WireGuard base64 keys can contain '/', which must be escaped
// so the data plane's PathValue hands back the unescaped key.
func TestDeregisterPeerEscapesBase64Key(t *testing.T) {
	h := &dataplaneHandler{}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	key := "ab/cd+ef="
	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	require.NoError(t, client.DeregisterPeer(t.Context(), key))

	require.Equal(t, http.MethodDelete, h.lastMethod)
	// The client must escape the base64 key in the path (the '/' would split
	// the path segment, and '+'/'=' are not safe raw either), exactly the
	// form the data plane's own handler test round-trips through PathValue.
	require.Equal(t, "/v2/peers/"+url.PathEscape(key), h.lastEscaped)
	require.Equal(t, "/v2/peers/ab/cd+ef=", h.lastPath, "the data plane's router decodes the escaped key back")
}

func TestClientRejectsLegacyDataPlaneRoutes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(infoResponse{PublicKey: "legacy", Endpoint: "legacy"})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := New(srv.URL, srv.Client(), "test-only-wireguard-control-token-0123456789")
	_, _, err := client.Info(t.Context())
	require.Error(t, err, "old data plane cannot acknowledge destination ACL support")
}
