// Package sysbox is the HTTP adapter for the sysbox topology contract declared
// in api/sysbox.v1.yaml. It satisfies reconcile.TopologyObserver and
// reconcile.TopologyActuator over net/http, and maps the wire JSON into the
// campaign kernel's core types. Nothing here retries, backs off, pools, or
// authenticates — those concerns belong to the wiring layer or a later task.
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
	"time"

	"github.com/pku-asal/cyberfield/internal/app/publish"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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
	base     *url.URL
	http     *http.Client
	now      func() time.Time
	applyTTL time.Duration
}

// NewClient builds a Client rooted at baseURL. applyTTL is how long sysbox gets
// to converge a topology from each Apply call: the ApplyRequest deadline_at is
// now+applyTTL. The TopologyActuator.Apply port carries no deadline, so the
// wiring layer owns this value — the same way the postgres adapter owns its
// rebuild budget rather than inventing a column for it.
func NewClient(baseURL string, applyTTL time.Duration) (*Client, error) {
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
	return &Client{
		base:     base,
		http:     http.DefaultClient,
		now:      time.Now,
		applyTTL: applyTTL,
	}, nil
}

// Compile-time assertions that Client satisfies both sysbox ports declared in
// internal/app/reconcile. Either failing to compile is a build break, not a
// test failure someone could skip past.
var (
	_ reconcile.TopologyObserver = (*Client)(nil)
	_ reconcile.TopologyActuator = (*Client)(nil)
	_ publish.TopologyPublisher  = (*Client)(nil)
)

// Observe reads one topology's convergence status. A 404 is absence — returned
// as (nil, nil), exactly the shape campaign.DecisionInput.Observed expects —
// and never as an error. Any other unexpected status is an error.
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
		// sysbox returns 200 with has_hcl=false for a topology that has never
		// been applied (its workspace exists but carries no HCL). That is
		// "does not exist" for the reconciler — it must trigger a create, not
		// be read as a live converging topology.
		if !wire.HasHCL {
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

// Apply converges a topology to revision as an upsert: the same call creates
// the topology on first use and converges it on every later call, so there is
// never any create-vs-update branching here.
func (c *Client) Apply(ctx context.Context, topologyName string, revision string, inputs map[string]string) error {
	if inputs == nil {
		inputs = map[string]string{}
	}
	payload := applyRequestWire{
		Revision:   revision,
		Inputs:     inputs,
		DeadlineAt: c.now().Add(c.applyTTL).Format(time.RFC3339),
	}

	req, err := c.jsonRequest(ctx, http.MethodPost, &url.URL{Path: "/v1/topologies/" + topologyName + "/apply"}, payload)
	if err != nil {
		return err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sysbox: apply %s: %w", topologyName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrTopologyNotFound
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return c.statusError(resp, fmt.Sprintf("apply %s", topologyName))
	}
	return nil
}

// Destroy tears down a topology's resources in reverse order. Idempotence is
// the caller's property — sysbox accepts a destroy of a topology that is
// already gone — so this just issues the call and reports the outcome.
func (c *Client) Destroy(ctx context.Context, topologyName string) error {
	return c.destroy(ctx, topologyName, false)
}

func (c *Client) destroy(ctx context.Context, topologyName string, allowUnsafeState bool) error {
	rel := &url.URL{Path: "/v1/topologies/" + topologyName + "/destroy"}
	if allowUnsafeState {
		rel.RawQuery = url.Values{"allow_unsafe_state": []string{"true"}}.Encode()
	}
	req, err := c.request(ctx, http.MethodPost, rel, nil)
	if err != nil {
		return err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sysbox: destroy %s: %w", topologyName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return ErrTopologyNotFound
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return c.statusError(resp, fmt.Sprintf("destroy %s", topologyName))
	}
	var accepted struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&accepted); err != nil || accepted.RunID == "" {
		// Older sysbox versions returned an empty 202 body. They already
		// completed the legacy destroy synchronously.
		return nil
	}
	return c.waitForDestroyRun(ctx, accepted.RunID)
}

// Release is the idempotent archive operation. A workspace that was never
// applied, or whose HCL was already removed after a successful destroy, has no
// runtime to tear down. We verify that the Sysbox resource inventory is empty
// before deleting metadata; a missing HCL alone is never treated as proof that
// resources are safe to remove.
func (c *Client) Release(ctx context.Context, topologyName string) error {
	err := c.Destroy(ctx, topologyName)
	if errors.Is(err, ErrTopologyNotFound) {
		return nil
	}
	if err == nil {
		return c.Delete(ctx, topologyName)
	}
	var responseErr *statusError
	if !errors.As(err, &responseErr) || responseErr.code != http.StatusBadRequest || !missingHCL(responseErr.detail) {
		return err
	}
	resources, inventoryErr := c.Resources(ctx, topologyName)
	if inventoryErr != nil {
		if errors.Is(inventoryErr, ErrTopologyNotFound) {
			return c.Delete(ctx, topologyName)
		}
		return fmt.Errorf("sysbox: verify missing-HCL resources %s: %w", topologyName, inventoryErr)
	}
	if len(resources) != 0 {
		if err := c.destroy(ctx, topologyName, true); err != nil {
			return fmt.Errorf("sysbox: release %s from persisted state: %w", topologyName, err)
		}
		return c.Delete(ctx, topologyName)
	}
	return c.Delete(ctx, topologyName)
}

// DestroySynchronous tells the reconciler that Destroy waits for sysbox's
// accepted run before returning, so it can safely remove metadata immediately.
func (c *Client) DestroySynchronous() bool { return true }

func (c *Client) waitForDestroyRun(ctx context.Context, runID string) error {
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := c.readRunStatus(waitCtx, runID)
		if err != nil {
			return fmt.Errorf("sysbox: wait destroy run %s: %w", runID, err)
		}
		switch status.Status {
		case "done":
			return nil
		case "failed", "cancelled":
			if status.Error == "" {
				status.Error = status.Status
			}
			return fmt.Errorf("sysbox: destroy run %s failed: %s", runID, status.Error)
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("sysbox: destroy run %s timed out: %w", runID, waitCtx.Err())
		case <-ticker.C:
		}
	}
}

func (c *Client) readRunStatus(ctx context.Context, runID string) (struct {
	Status string `json:"status"`
	Error  string `json:"error"`
}, error) {
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/runs/" + runID}, nil)
	if err != nil {
		return out, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, c.statusError(resp, "read run "+runID)
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return out, err
	}
	return out, nil
}

// Delete removes a topology's metadata/workspace from sysbox. It is the
// companion to Destroy on the archive path: Destroy tears down resources,
// Delete drops the workspace record that destroy leaves behind. force=true is
// passed because the caller has already released the resources — Delete here
// only ever removes metadata, never touches external resources. A 404 (the
// workspace is already gone) is idempotent success.
func (c *Client) Delete(ctx context.Context, topologyName string) error {
	rel := &url.URL{
		Path:     "/v1/topologies/" + topologyName,
		RawQuery: url.Values{"force": []string{"true"}}.Encode(),
	}
	req, err := c.request(ctx, http.MethodDelete, rel, nil)
	if err != nil {
		return err
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("sysbox: delete %s: %w", topologyName, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNotFound:
		return nil
	default:
		return c.statusError(resp, fmt.Sprintf("delete %s", topologyName))
	}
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

func missingHCL(detail string) bool {
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(detail), &payload) != nil {
		return false
	}
	return strings.Contains(payload.Error, "read HCL file") && strings.Contains(payload.Error, "no such file or directory")
}
