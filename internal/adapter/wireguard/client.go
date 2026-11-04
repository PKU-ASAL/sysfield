// Package wireguard is the HTTP adapter for the cyberfield-wg data plane. It
// satisfies app/access.Dataplane over net/http: ask the data plane for its own
// public key and endpoint, register a peer, and deregister a peer again. It
// knows nothing about the control plane's competition domain — only peer
// vocabulary (public key, allowed IPs, tunnel IP) appears here, exactly like
// the data plane it talks to.
package wireguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
)

// maxErrorBody bounds how much of an unexpected response body the client
// echoes into an error message, so a misbehaving server cannot force an
// unbounded read.
const maxErrorBody = 512

// Client speaks the cyberfield-wg HTTP contract. It holds no mutable state
// after construction, so a single instance may be shared across goroutines.
type Client struct {
	controlToken string
	baseURL      string
	http         *http.Client
}

// New builds a Client rooted at baseURL, e.g. "http://127.0.0.1:9881". A nil
// httpClient falls back to http.DefaultClient. baseURL must be a well-formed
// absolute http(s) URL; a malformed value surfaces at request time, not here.
func New(baseURL string, httpClient *http.Client, controlToken string) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	// This credential belongs only to the configured service, including its
	// port. Never forward it through redirects or mutate a shared client.
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{controlToken: controlToken, baseURL: strings.TrimRight(baseURL, "/"), http: &client}
}

// Compile-time assertion that Client satisfies the Dataplane port declared in
// internal/app/access. A failure to compile is a build break, not a test
// failure someone could skip past.
var _ appaccess.Dataplane = (*Client)(nil)

// infoResponse is the wire shape of GET /v2/info.
type infoResponse struct {
	PublicKey string `json:"public_key"`
	Endpoint  string `json:"endpoint"`
	PeerScope bool   `json:"peer_scope,omitempty"`
}

// registerPeerRequest is the wire shape of POST /v2/peers.
type registerPeerRequest struct {
	DestinationCIDRs []string  `json:"destination_cidrs"`
	ExpiresAt        time.Time `json:"expires_at"`
	PublicKey        string    `json:"public_key"`
	AllowedIPs       []string  `json:"allowed_ips"`
	TunnelIP         string    `json:"tunnel_ip"`
}

// Info asks the data plane for its own public key and advertised endpoint, the
// two values the control plane serializes into a peer's WireGuard config.
func (c *Client) Info(ctx context.Context) (publicKey, endpoint string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v2/info", nil)
	if err != nil {
		return "", "", fmt.Errorf("wireguard: build info request: %w", err)
	}

	resp, err := c.do(req)
	if err != nil {
		return "", "", fmt.Errorf("wireguard: info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", c.statusError(resp, "info")
	}

	var wire infoResponse
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return "", "", fmt.Errorf("wireguard: info: decode body: %w", err)
	}
	return wire.PublicKey, wire.Endpoint, nil
}

// RegisterPeer registers one peer with the data plane. The data plane answers
// 202 on success; any other status is an error.
func (c *Client) RegisterPeer(ctx context.Context, peer coreaccess.PeerAccess) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(registerPeerRequest{
		PublicKey:        peer.PublicKey,
		AllowedIPs:       []string{peer.TunnelIP + "/32"},
		TunnelIP:         peer.TunnelIP,
		DestinationCIDRs: peer.DestinationCIDRs,
		ExpiresAt:        peer.ExpiresAt,
	}); err != nil {
		return fmt.Errorf("wireguard: encode register peer body: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v2/peers", &buf)
	if err != nil {
		return fmt.Errorf("wireguard: build register peer request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("wireguard: register peer: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusAccepted {
		return c.statusError(resp, "register peer")
	}
	return nil
}

// DeregisterPeer requires an explicit v2 deletion acknowledgement.
// A 404 can mean an old data plane or wrong route and must not release an address.
func (c *Client) DeregisterPeer(ctx context.Context, publicKey string) error {
	// WireGuard base64 keys can contain '/', '+', and '=', all of which are
	// unsafe raw in a path segment; url.PathEscape encodes them so the data
	// plane's PathValue hands back the unescaped key.
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/v2/peers/"+url.PathEscape(publicKey), nil)
	if err != nil {
		return fmt.Errorf("wireguard: build deregister peer request: %w", err)
	}

	resp, err := c.do(req)
	if err != nil {
		return fmt.Errorf("wireguard: deregister peer: %w", err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	default:
		return c.statusError(resp, "deregister peer")
	}
}

// statusError builds a diagnosable error for an unexpected status, including a
// bounded slice of the response body.
func (c *Client) statusError(resp *http.Response, what string) error {
	log.Printf("wireguard: %s failed status=%d", what, resp.StatusCode)
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	detail := strings.TrimSpace(string(body))
	if detail == "" {
		return fmt.Errorf("wireguard: %s: unexpected status %s", what, resp.Status)
	}
	return fmt.Errorf("wireguard: %s: unexpected status %s: %s", what, resp.Status, detail)
}

// ValidateControlToken rejects unconfigured credentials without disclosing them.
func ValidateControlToken(token string) error {
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return fmt.Errorf("CYBERFIELD_WG_CONTROL_TOKEN must contain at least 32 characters without whitespace")
	}
	return nil
}

func (c *Client) do(req *http.Request) (*http.Response, error) {
	if err := ValidateControlToken(c.controlToken); err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.controlToken)
	resp, err := c.http.Do(req)
	if err != nil {
		// Even wrapped transport errors can contain URLs or response headers.
		// Only log a bounded category; preserve the original error for callers.
		log.Printf("wireguard: request failed method=%s host=%q error_kind=%s", req.Method, req.URL.Host, transportErrorKind(err))
	}
	return resp, err
}

func transportErrorKind(err error) string {
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return "timeout"
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var network *net.OpError
	if errors.As(err, &network) {
		return "network"
	}
	return "transport"
}
