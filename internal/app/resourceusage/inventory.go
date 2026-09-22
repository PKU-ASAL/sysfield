// Package resourceusage joins runtime resources to competition ownership.
// It contains no container-runtime or metrics-vendor dependencies.
package resourceusage

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// Resource describes identity, not utilization. An absent ExternalID means the
// provider did not report an instance; it must not be replaced with a node name.
type Resource struct {
	Resource   string
	Name       string
	Type       string
	Provider   string
	ExternalID string
	Status     string
}
type Inventory interface {
	Resources(context.Context, string) ([]Resource, error)
}

// Owner is the attribution of a concrete runtime instance at discovery time.
// HostID identifies the runtime host, not the HTTP server serving its inventory.
type Owner struct {
	HostID       string
	Topology     string
	CampaignID   string
	TeamID       string
	AssignmentID string
	Generation   int
	Resource     Resource
}

// Discover derives topology names from authoritative assignment fields. It
// never parses campaign/team IDs from delimiter-separated runtime names.
func Discover(ctx context.Context, inventory Inventory, hostID string, assignment campaign.Assignment) ([]Owner, error) {
	if hostID == "" {
		return nil, fmt.Errorf("resource usage: host identity is required")
	}
	topology, err := campaign.DeriveTopologyName(assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
	if err != nil {
		return nil, err
	}
	resources, err := inventory.Resources(ctx, topology)
	if err != nil {
		return nil, err
	}
	out := make([]Owner, 0, len(resources))
	for _, resource := range resources {
		// Networks and unresolved nodes have no attributable compute instance.
		if resource.Type != "node" || resource.Provider == "" || resource.ExternalID == "" {
			continue
		}
		out = append(out, Owner{HostID: hostID, Topology: topology, CampaignID: assignment.CampaignID, TeamID: assignment.TeamID, AssignmentID: assignment.ID, Generation: assignment.Generation, Resource: resource})
	}
	return out, nil
}
