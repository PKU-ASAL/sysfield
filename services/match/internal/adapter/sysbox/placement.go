package sysbox

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"net/http"
	"net/url"
	"time"
)

// GetPlacement reads Sysbox's stable placement projection. A missing binding
// is an error because access must never guess a controller-local gateway.
func (c *Client) GetPlacement(ctx context.Context, topologyName string) (access.TopologyPlacement, error) {
	if !resourceTopologyName.MatchString(topologyName) {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: invalid placement topology")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/topologies/" + topologyName + "/placement"}, nil)
	if err != nil {
		return access.TopologyPlacement{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: get placement %s: %w", topologyName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return access.TopologyPlacement{}, c.statusError(resp, fmt.Sprintf("get placement %s", topologyName))
	}
	var wire placementWire
	if err := decodeOperation(resp.Body, &wire); err != nil {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: get placement %s: decode body: %w", topologyName, err)
	}
	boundAt, err := time.Parse(time.RFC3339, wire.BoundAt)
	if err != nil {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: get placement %s: parse bound_at: %w", topologyName, err)
	}
	if wire.SchemaVersion != placementSchemaVersion || wire.Protocol != placementProtocol {
		return access.TopologyPlacement{}, fmt.Errorf("sysbox: get placement %s: unsupported placement projection (schema %d, protocol %q)", topologyName, wire.SchemaVersion, wire.Protocol)
	}
	return access.TopologyPlacement{Topology: wire.Topology, Worker: wire.AgentID, Protocol: wire.Protocol, BoundAt: boundAt}, nil
}

// The placement projection this adapter understands. The protocol name is
// also what the control plane records with a placement it decided itself.
const (
	placementSchemaVersion = 1
	placementProtocol      = "agent.v1"
)

type placementWire struct {
	SchemaVersion int    `json:"schema_version"`
	Topology      string `json:"topology"`
	AgentID       string `json:"agent_id"`
	Protocol      string `json:"protocol"`
	BoundAt       string `json:"bound_at"`
}
