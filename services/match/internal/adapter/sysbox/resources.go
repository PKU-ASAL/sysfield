package sysbox

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var resourceTopologyName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Resources reuses Sysbox's existing provider-neutral resource health endpoint.
// Missing inventories and transport failures are errors, not empty resource sets.
func (c *Client) Resources(ctx context.Context, topology string) ([]resourceusage.Resource, error) {
	if !resourceTopologyName.MatchString(topology) {
		return nil, fmt.Errorf("sysbox: invalid topology name")
	}
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/topologies/" + topology + "/resources"}, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("sysbox: resource inventory: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrTopologyNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("sysbox: resource inventory status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > 4<<20 {
		return nil, fmt.Errorf("sysbox: resource inventory exceeds size limit")
	}
	var payload struct {
		Resources *[]struct {
			Resource    string `json:"resource"`
			Name        string `json:"name"`
			Type        string `json:"type"`
			Provider    string `json:"provider"`
			Status      string `json:"status"`
			Observation *struct {
				ExternalID string `json:"external_id"`
			} `json:"observation"`
		} `json:"resources"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, fmt.Errorf("sysbox: decode resource inventory: %w", err)
	}
	if payload.Resources == nil {
		return nil, fmt.Errorf("sysbox: resource inventory missing resources field")
	}
	out := make([]resourceusage.Resource, 0, len(*payload.Resources))
	for _, r := range *payload.Resources {
		item := resourceusage.Resource{Resource: r.Resource, Name: r.Name, Type: strings.TrimPrefix(r.Type, "sysbox_"), Provider: r.Provider, Status: r.Status}
		if r.Observation != nil {
			item.ExternalID = r.Observation.ExternalID
		}
		out = append(out, item)
	}
	return out, nil
}

var _ resourceusage.Inventory = (*Client)(nil)
