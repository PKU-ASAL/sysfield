package sysbox

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// ObserveReleaseAbsence consumes the catalog's explicit absence verdict, never
// an HTTP 404. It trusts the configured Sysbox instance's durable catalog; it
// is not a physical resource scan or recovery from lost provider metadata.
func (c *Client) ObserveReleaseAbsence(ctx context.Context, topology string) (bool, error) {
	if !resourceTopologyName.MatchString(topology) {
		return false, fmt.Errorf("invalid release topology")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/topologies/" + topology}, nil)
	if err != nil {
		return false, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false, c.statusError(resp, "observe release catalog")
	}
	var wire struct {
		Name             string `json:"name"`
		HasHCL           *bool  `json:"has_hcl"`
		HasState         *bool  `json:"has_state"`
		ActiveRunID      string `json:"active_run_id"`
		PlacementAgentID string `json:"placement_agent_id"`
		Status           struct {
			Phase campaign.Phase `json:"phase"`
		} `json:"status"`
	}
	if err := decodeOperation(resp.Body, &wire); err != nil {
		return false, err
	}
	if wire.Name != topology || wire.HasHCL == nil || wire.HasState == nil {
		return false, fmt.Errorf("release catalog identity or fields are unconfirmed")
	}
	switch wire.Status.Phase {
	case campaign.PhaseGone:
		if *wire.HasHCL || *wire.HasState || wire.ActiveRunID != "" || wire.PlacementAgentID != "" {
			return false, fmt.Errorf("release catalog absence contradicts retained evidence")
		}
		return true, nil
	case campaign.PhaseConverging, campaign.PhaseReady, campaign.PhaseFailed, campaign.PhaseDestroying, campaign.PhaseDestroyed, campaign.PhaseUnknown:
		return false, nil
	default:
		return false, fmt.Errorf("release catalog phase is unconfirmed")
	}
}

var _ reconcile.ReleaseAbsenceObserver = (*Client)(nil)
