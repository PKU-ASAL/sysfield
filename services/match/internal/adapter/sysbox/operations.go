package sysbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

var operationKeyPattern = regexp.MustCompile(`^[A-Za-z0-9:_-]{1,128}$`)

func decodeOperation(body io.Reader, out any) error {
	raw, err := io.ReadAll(io.LimitReader(body, (1<<20)+1))
	if err != nil {
		return err
	}
	if len(raw) > 1<<20 {
		return fmt.Errorf("operation response too large")
	}
	return json.Unmarshal(raw, out)
}

// SubmitDestroy performs one bounded, keyed request. It never waits for the
// run and never accepts a missing receipt as success.
func (c *Client) SubmitDestroy(ctx context.Context, request reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	if !resourceTopologyName.MatchString(request.Topology) || !operationKeyPattern.MatchString(request.OperationKey) {
		return reconcile.OperationReceipt{}, fmt.Errorf("sysbox: destroy topology and operation key are required")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rel := &url.URL{Path: "/v1/topologies/" + request.Topology + "/destroy"}
	if request.UnsafeState {
		rel.RawQuery = url.Values{"allow_unsafe_state": []string{"true"}}.Encode()
	}
	req, err := c.request(ctx, http.MethodPost, rel, nil)
	if err != nil {
		return reconcile.OperationReceipt{}, err
	}
	req.Header.Set("Idempotency-Key", request.OperationKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return reconcile.OperationReceipt{}, fmt.Errorf("sysbox: submit destroy %s: %w", request.Topology, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return reconcile.OperationReceipt{}, ErrTopologyNotFound
	}
	if resp.StatusCode != http.StatusAccepted {
		if resp.StatusCode == http.StatusConflict {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			slog.Warn("sysbox destroy conflict", "topology", request.Topology, "key", request.OperationKey, "body", strings.TrimSpace(string(body)))
		}
		return reconcile.OperationReceipt{}, c.statusError(resp, fmt.Sprintf("submit destroy %s", request.Topology))
	}
	var wire struct {
		RunID string `json:"run_id"`
	}
	if err := decodeOperation(resp.Body, &wire); err != nil {
		return reconcile.OperationReceipt{}, fmt.Errorf("sysbox: submit destroy %s: decode receipt: %w", request.Topology, err)
	}
	if wire.RunID == "" {
		return reconcile.OperationReceipt{}, fmt.Errorf("sysbox: submit destroy %s: receipt missing run_id", request.Topology)
	}
	return reconcile.OperationReceipt{ExternalRef: wire.RunID}, nil
}

// ObserveOperation performs one bounded run read. A provider status unknown to
// this client is deliberately preserved as OperationStateUnknown; it is never
// treated as completion.
func (c *Client) ObserveOperation(ctx context.Context, externalRef, expectedTopology, expectedOperationKey string) (reconcile.OperationObservation, error) {
	return c.observeOperation(ctx, externalRef, expectedTopology, expectedOperationKey, "destroy")
}
func (c *Client) ObserveApply(ctx context.Context, externalRef, topology, key string) (reconcile.OperationObservation, error) {
	return c.observeOperation(ctx, externalRef, topology, key, "apply")
}
func (c *Client) observeOperation(ctx context.Context, externalRef, expectedTopology, expectedOperationKey, kind string) (reconcile.OperationObservation, error) {
	if !resourceTopologyName.MatchString(externalRef) || !resourceTopologyName.MatchString(expectedTopology) || !operationKeyPattern.MatchString(expectedOperationKey) {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: operation reference is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/runs/" + externalRef}, nil)
	if err != nil {
		return reconcile.OperationObservation{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: %w", externalRef, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return reconcile.OperationObservation{}, c.statusError(resp, fmt.Sprintf("observe operation %s", externalRef))
	}
	var wire struct {
		ID             string          `json:"id"`
		InputsRequired bool            `json:"inputs_required"`
		Op             string          `json:"op"`
		Operation      string          `json:"operation"`
		Topology       string          `json:"topology"`
		OperationKey   string          `json:"operation_key"`
		Status         string          `json:"status"`
		Error          string          `json:"error"`
		ErrorCode      string          `json:"error_code"`
		ErrorClass     string          `json:"error_class"`
		AgentID        string          `json:"agent_id"`
		QueuedAt       time.Time       `json:"queued_at"`
		StartedAt      time.Time       `json:"started_at"`
		Revision       string          `json:"revision"`
		Attempt        int             `json:"attempt"`
		LeaseOwner     string          `json:"lease_owner"`
		Target         string          `json:"target"`
		Cleanup        *cleanupReceipt `json:"cleanup"`
		Coordinator    bool            `json:"coordinator"`
		Fence          int64           `json:"fence"`
	}
	if err := decodeOperation(resp.Body, &wire); err != nil {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: decode: %w", externalRef, err)
	}
	if wire.ID == "" || wire.Topology == "" || wire.OperationKey == "" || wire.Status == "" {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: incomplete observation", externalRef)
	}
	if wire.ID != externalRef || wire.Topology != expectedTopology || wire.OperationKey != expectedOperationKey || wire.Op != kind || (wire.Operation != "" && wire.Operation != kind) {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: identity mismatch", externalRef)
	}
	state := reconcile.OperationStateUnknown
	switch wire.Status {
	case "queued", "assigned":
		state = reconcile.OperationStateSubmitted
	case "running":
		state = reconcile.OperationStateRunning
	case "done":
		if wire.Coordinator {
			// A topology runs on exactly one host. A coordinator run has no
			// owning host and therefore no receipt that could prove release.
			return reconcile.OperationObservation{}, fmt.Errorf("sysbox: coordinator runs are not supported: a topology runs on one host")
		} else if kind == "destroy" {
			receipt := wire.Cleanup
			if wire.Error != "" || wire.ErrorCode != "" || wire.StartedAt.IsZero() || wire.StartedAt.Before(wire.QueuedAt) || wire.Target != "" || !receipt.valid(expectedTopology) || receipt.RunID != wire.ID || receipt.AgentID != wire.AgentID || !receipt.QueuedAt.Equal(wire.QueuedAt) || receipt.Revision != wire.Revision || receipt.Attempt != wire.Attempt || receipt.LeaseOwner != wire.LeaseOwner || receipt.ObservedAt.Before(wire.StartedAt) {
				return reconcile.OperationObservation{}, fmt.Errorf("sysbox: destroy completion lacks matching cleanup receipt")
			}
		}
		state = reconcile.OperationStateSucceeded
	case "failed":
		state = reconcile.OperationStateFailed
	case "cancelled":
		state = reconcile.OperationStateCancelled
	}
	return reconcile.OperationObservation{InputsRequired: wire.InputsRequired, ExternalRef: wire.ID, Topology: wire.Topology, OperationKey: wire.OperationKey, State: state, Error: wire.Error, ErrorCode: wire.ErrorCode, ErrorClass: wire.ErrorClass}, nil
}

var _ reconcile.DestroyRuntime = (*Client)(nil)
