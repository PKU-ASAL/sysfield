package sysbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
)

// SubmitDestroy performs exactly one modern destroy request. Unlike the
// legacy Destroy method it never waits for the run and never accepts a missing
// receipt as success.
func (c *Client) SubmitDestroy(ctx context.Context, request reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	if request.Topology == "" || request.OperationKey == "" {
		return reconcile.OperationReceipt{}, fmt.Errorf("sysbox: destroy topology and operation key are required")
	}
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
		return reconcile.OperationReceipt{}, c.statusError(resp, fmt.Sprintf("submit destroy %s", request.Topology))
	}
	var wire struct {
		RunID string `json:"run_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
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
	if externalRef == "" || expectedTopology == "" || expectedOperationKey == "" {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: operation reference is required")
	}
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
		ID           string `json:"id"`
		Topology     string `json:"topology"`
		OperationKey string `json:"operation_key"`
		Status       string `json:"status"`
		Error        string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&wire); err != nil {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: decode: %w", externalRef, err)
	}
	if wire.ID == "" || wire.Topology == "" || wire.OperationKey == "" || wire.Status == "" {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: incomplete observation", externalRef)
	}
	if wire.ID != externalRef || wire.Topology != expectedTopology || wire.OperationKey != expectedOperationKey {
		return reconcile.OperationObservation{}, fmt.Errorf("sysbox: observe operation %s: identity mismatch", externalRef)
	}
	state := reconcile.OperationStateUnknown
	switch wire.Status {
	case "queued", "assigned":
		state = reconcile.OperationStateSubmitted
	case "running":
		state = reconcile.OperationStateRunning
	case "done":
		state = reconcile.OperationStateSucceeded
	case "failed":
		state = reconcile.OperationStateFailed
	case "cancelled":
		state = reconcile.OperationStateCancelled
	}
	return reconcile.OperationObservation{ExternalRef: wire.ID, Topology: wire.Topology, OperationKey: wire.OperationKey, State: state, Error: wire.Error, ErrorCode: wire.Status}, nil
}

var _ reconcile.DestroyRuntime = (*Client)(nil)
