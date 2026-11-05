// Package sysbox is the HTTP adapter for the sysbox topology contract declared
// in api/sysbox.v1.yaml. It satisfies reconcile.TopologyObserver and
// durable resource-operation ports over net/http, and maps the wire JSON into the
// campaign kernel's core types. Retries and backoff belong to the caller;
// authentication is limited to a caller-supplied Sysbox API bearer token.
package sysbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/publish"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// maxErrorBody bounds how much of an unexpected response body the client
// echoes into an error message, so a misbehaving server cannot force an
// unbounded read.
const maxErrorBody = 512

var ErrTopologyNotFound = errors.New("sysbox: topology not found")

type statusError struct {
	code   int
	status string
	what   string
	detail string
}

func (e *statusError) Error() string {
	if e.detail == "" {
		return fmt.Sprintf("sysbox: %s: unexpected status %s", e.what, e.status)
	}
	return fmt.Sprintf("sysbox: %s: unexpected status %s: %s", e.what, e.status, e.detail)
}

// Client speaks the sysbox topology contract over HTTP. It holds no mutable
// state after construction, so a single instance may be shared across
// goroutines.
type Client struct {
	base  *url.URL
	http  *http.Client
	token string
}

// NewClient builds a bounded-operation client. Deadlines are persisted by the application journal.
func NewClient(baseURL string) (*Client, error) {
	return NewClientWithToken(baseURL, "")
}

// NewClientWithToken authenticates all Sysbox requests without placing secrets
// in URLs. Redirects are rejected so credentials never cross an API boundary.
func NewClientWithToken(baseURL, token string) (*Client, error) {
	for _, ch := range token {
		if ch <= ' ' || ch >= 127 {
			return nil, fmt.Errorf("sysbox: API token must contain only visible ASCII characters")
		}
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("sysbox: parse base url %q: %w", baseURL, err)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("sysbox: base url %q must be http or https", baseURL)
	}
	if base.Host == "" {
		return nil, fmt.Errorf("sysbox: base url %q has no host", baseURL)
	}
	client := &http.Client{CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &Client{base: base, http: client, token: token}, nil
}

// Compile-time assertions that Client satisfies both sysbox ports declared in
// internal/app/reconcile. Either failing to compile is a build break, not a
// test failure someone could skip past.
var (
	_ reconcile.TopologyObserver = (*Client)(nil)
	_ reconcile.ApplyRuntime     = (*Client)(nil)
	_ reconcile.DestroyRuntime   = (*Client)(nil)
	_ reconcile.CleanupRuntime   = (*Client)(nil)
	_ publish.TopologyPublisher  = (*Client)(nil)
)

// Observe reads one topology's convergence status. Absence is returned as
// (nil, nil), exactly the shape campaign.DecisionInput.Observed expects, and
// never as an error. A topology is absent only when:
//
//   - GET returns 404, or
//   - the response's phase is "gone", or
//   - a 200 carries no durability evidence at all: no HCL pointer, no
//     committed state, no in-flight run and no placement.
//
// has_hcl=false is deliberately NOT absence. A keyed Apply materializes an
// immutable revision without publishing the mutable workspace pointer, so a
// live, ready keyed topology reports has_hcl=false. Treating that as absence
// made the reconciler create a duplicate topology every round and never
// observe readiness. Any other unexpected status is an error.
func (c *Client) Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error) {
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/topologies/" + topologyName}, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sysbox: observe %s: %w", topologyName, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var wire topologyWire
		if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
			return nil, fmt.Errorf("sysbox: observe %s: decode body: %w", topologyName, err)
		}
		if wire.Status.Phase == string(campaign.PhaseGone) {
			return nil, nil
		}
		if !wire.HasHCL && !wire.HasState && wire.ActiveRunID == "" && wire.PlacementAgentID == "" {
			return nil, nil
		}
		status, err := wire.toCore()
		if err != nil {
			return nil, fmt.Errorf("sysbox: observe %s: %w", topologyName, err)
		}
		return status, nil
	case http.StatusNotFound:
		return nil, nil
	default:
		return nil, c.statusError(resp, fmt.Sprintf("observe %s", topologyName))
	}
}

// ListManaged returns every topology name carrying prefix, for orphan
// detection. The contract's response is an object { "topologies": [...] }.
func (c *Client) ListManaged(ctx context.Context, prefix string) ([]string, error) {
	rel := &url.URL{
		Path:     "/v1/topologies",
		RawQuery: url.Values{"prefix": []string{prefix}}.Encode(),
	}
	req, err := c.request(ctx, http.MethodGet, rel, nil)
	if err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sysbox: list topologies: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, c.statusError(resp, "list topologies")
	}

	var wire listTopologiesWire
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return nil, fmt.Errorf("sysbox: list topologies: decode body: %w", err)
	}
	names := make([]string, 0, len(wire.Topologies))
	for _, topology := range wire.Topologies {
		names = append(names, topology.Name)
	}
	return names, nil
}

// Publish uploads a whole sysbox project directory tree to POST /v1/revisions
// and returns the content-addressed revision digest. File bytes are sent as
// UTF-8 text (the JSON string's bytes are the raw file bytes), so sysbox's
// digest over those bytes matches this control plane's digest over the same
// bytes. Binary files are not supported yet — that needs a base64/multipart
// channel on sysbox's side (see docs/design/access-dataplane.md's counterpart).
// Publishing the same tree twice is sysbox's idempotence, not this client's:
// it just issues the call and reports the outcome.
func (c *Client) Publish(ctx context.Context, files map[string][]byte) (string, error) {
	texts := make(map[string]string, len(files))
	for path, content := range files {
		texts[path] = string(content)
	}

	req, err := c.jsonRequest(ctx, http.MethodPost, &url.URL{Path: "/v1/revisions"}, publishRevisionRequestWire{Files: texts})
	if err != nil {
		return "", err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("sysbox: publish revision: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		return "", c.statusError(resp, "publish revision")
	}

	var wire publishRevisionResponseWire
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return "", fmt.Errorf("sysbox: publish revision: decode body: %w", err)
	}
	return wire.Revision, nil
}

// request builds a request against the client's base URL, resolving rel as a
// relative reference so a base with a path prefix still composes correctly.
func (c *Client) request(ctx context.Context, method string, rel *url.URL, body io.Reader) (*http.Request, error) {
	target := c.base.ResolveReference(rel)
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, fmt.Errorf("sysbox: build %s %s: %w", method, target.String(), err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}

// jsonRequest is request plus a JSON body and the matching content type.
func (c *Client) jsonRequest(ctx context.Context, method string, rel *url.URL, payload any) (*http.Request, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(payload); err != nil {
		return nil, fmt.Errorf("sysbox: encode %s body: %w", method, err)
	}
	req, err := c.request(ctx, method, rel, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return req, nil
}

// statusError builds a diagnosable error for an unexpected status, including a
// bounded slice of the response body.
func (c *Client) statusError(resp *http.Response, what string) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	detail := strings.TrimSpace(string(body))
	return &statusError{code: resp.StatusCode, status: resp.Status, what: what, detail: detail}
}
