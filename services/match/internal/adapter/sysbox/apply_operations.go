package sysbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

// SubmitApply never synthesizes a deadline or falls back to unkeyed Apply.
func (c *Client) SubmitApply(ctx context.Context, r reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	if !resourceTopologyName.MatchString(r.Topology) || !operationKeyPattern.MatchString(r.OperationKey) || !strings.HasPrefix(r.Revision, "sha256:") || r.Deadline.IsZero() {
		return reconcile.OperationReceipt{}, fmt.Errorf("invalid immutable apply request")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	inputs := r.Inputs
	if inputs == nil {
		inputs = map[string]string{}
	}
	req, err := c.jsonRequest(ctx, http.MethodPost, &url.URL{Path: "/v1/topologies/" + r.Topology + "/apply"}, applyRequestWire{Revision: r.Revision, Inputs: inputs, DeadlineAt: r.Deadline.UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return reconcile.OperationReceipt{}, err
	}
	req.Header.Set("Idempotency-Key", r.OperationKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return reconcile.OperationReceipt{}, fmt.Errorf("submit apply: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		var refusal struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &refusal)
		slog.Warn("sysbox apply conflict", "topology", r.Topology, "key", r.OperationKey, "body", strings.TrimSpace(string(body)))
		// The scheduler refuses before it creates a run and reports why in
		// this fixed prefix (capacity, stale heartbeat, unschedulable agent).
		// The request is admissible later, so it is not a payload conflict.
		if strings.HasPrefix(refusal.Error, "capacity admission rejected:") {
			return reconcile.OperationReceipt{}, reconcile.ErrApplyAdmissionRefused
		}
		return reconcile.OperationReceipt{}, reconcile.ErrApplyPayloadConflict
	}
	if resp.StatusCode != http.StatusAccepted {
		return reconcile.OperationReceipt{}, c.statusError(resp, "submit apply")
	}
	var wire struct {
		RunID string `json:"run_id"`
	}
	if err = decodeOperation(resp.Body, &wire); err != nil {
		return reconcile.OperationReceipt{}, fmt.Errorf("decode apply receipt: %w", err)
	}
	if !resourceTopologyName.MatchString(wire.RunID) {
		return reconcile.OperationReceipt{}, fmt.Errorf("invalid apply receipt")
	}
	return reconcile.OperationReceipt{ExternalRef: wire.RunID}, nil
}

var _ reconcile.ApplyRuntime = (*Client)(nil)
