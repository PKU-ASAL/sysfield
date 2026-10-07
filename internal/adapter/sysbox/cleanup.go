package sysbox

import (
	"context"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
)

// InspectResources is the bounded cleanup read. It delegates to the existing
// strict inventory decoder; missing inventories remain errors and are never
// converted into an empty list.
func (c *Client) InspectResources(ctx context.Context, topology string) ([]reconcile.RuntimeResource, error) {
	resources, err := c.Resources(ctx, topology)
	if err != nil {
		return nil, err
	}
	out := make([]reconcile.RuntimeResource, 0, len(resources))
	for _, resource := range resources {
		out = append(out, reconcile.RuntimeResource{
			Resource: resource.Resource, Name: resource.Name, Type: resource.Type,
			Provider: resource.Provider, ExternalID: resource.ExternalID, Status: resource.Status,
		})
	}
	return out, nil
}

// DeleteMetadata only removes Sysbox workspace metadata. It does not submit a
// destroy operation and therefore must be called only after the caller has
// observed completion and confirmed an empty inventory.
func (c *Client) DeleteMetadata(ctx context.Context, topology string) error {
	return c.Delete(ctx, topology)
}

var _ reconcile.CleanupRuntime = (*Client)(nil)
