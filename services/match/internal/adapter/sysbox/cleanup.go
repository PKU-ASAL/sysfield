package sysbox

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

// InspectResources requires authoritative backend inspection. A cached 404,
// missing fields or an active operation never establishes resource absence.
func (c *Client) InspectResources(ctx context.Context, topology string) ([]reconcile.RuntimeResource, error) {
	if !resourceTopologyName.MatchString(topology) {
		return nil, fmt.Errorf("invalid cleanup topology")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/topologies/" + topology + "/cleanup-inspection"}, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, c.statusError(resp, "inspect cleanup resources")
	}
	var wire struct {
		Resources     []json.RawMessage `json:"resources"`
		Active        []json.RawMessage `json:"active_operations"`
		State         *bool             `json:"state_exists"`
		Metadata      *bool             `json:"metadata_exists"`
		Unfinished    []json.RawMessage `json:"unfinished_actions"`
		ReceiptStatus string            `json:"cleanup_receipt_status"`
		Receipt       *cleanupReceipt   `json:"cleanup_receipt"`
		TopologyUID   string            `json:"topology_uid"`
		StateSerial   int64             `json:"state_serial"`
	}
	if err = decodeOperation(resp.Body, &wire); err != nil {
		return nil, err
	}
	if wire.Resources == nil || wire.Active == nil || wire.State == nil || wire.Metadata == nil || wire.Unfinished == nil {
		return nil, fmt.Errorf("incomplete cleanup inspection")
	}
	if len(wire.Active) > 0 {
		return nil, fmt.Errorf("cleanup has active operations")
	}
	if len(wire.Unfinished) > 0 {
		return nil, fmt.Errorf("cleanup has unfinished actions")
	}
	if !*wire.State || wire.ReceiptStatus != "current_recorded" || !wire.Receipt.valid(topology) || wire.Receipt.TopologyUID != wire.TopologyUID || wire.Receipt.StateSerial != wire.StateSerial {
		// A distributed parent has no local provider state or owning-host
		// receipt. Only its complete, bound child journal can establish absence.
		if len(wire.Resources) != 0 {
			return nil, fmt.Errorf("cleanup retains local resources")
		}
		if err := c.inspectDistributedCleanup(ctx, topology); err != nil {
			return nil, fmt.Errorf("cleanup lacks current recorded receipt: %w", err)
		}
	}
	// Cleanup needs only the number of retained resource records. Do not make
	// inventory identity optionality an excuse to discard nonempty resources.
	return make([]reconcile.RuntimeResource, len(wire.Resources)), nil
}

// DeleteMetadata only removes Sysbox workspace metadata. It does not submit a
// destroy operation and therefore must be called only after the caller has
// observed completion and confirmed an empty inventory.
func (c *Client) DeleteMetadata(ctx context.Context, topology string) error {
	if !resourceTopologyName.MatchString(topology) {
		return fmt.Errorf("sysbox: invalid topology")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodDelete, &url.URL{Path: "/v1/topologies/" + topology}, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return c.statusError(resp, "delete confirmed empty topology metadata")
}

var _ reconcile.CleanupRuntime = (*Client)(nil)
