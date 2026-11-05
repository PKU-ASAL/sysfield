package sysbox

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// CheckRuntimeCapabilities checks runtime execution compatibility against the actual endpoint.
// This is compatibility discovery, not evidence of successful deployment E2E.
func (c *Client) CheckRuntimeCapabilities(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/capabilities"}, nil)
	if err != nil {
		return fmt.Errorf("runtime capability request failed")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("runtime capability probe unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("runtime capabilities unavailable: HTTP %d", resp.StatusCode)
	}
	var caps struct {
		Protocol               string `json:"protocol"`
		Apply                  bool   `json:"durable_apply"`
		Destroy                bool   `json:"keyed_destroy"`
		Cleanup                bool   `json:"cleanup_inspection"`
		ClaimReplay            bool   `json:"claim_replay"`
		SingleAPI              bool   `json:"single_api_execution"`
		CleanupReceiptProtocol int    `json:"cleanup_receipt_protocol"`
		RunErrorProtocol       int    `json:"run_error_protocol"`
	}
	if err = decodeOperation(resp.Body, &caps); err != nil {
		return fmt.Errorf("invalid runtime capability response")
	}
	if (caps.Protocol != "sysbox-runtime-v1" && caps.Protocol != "sysfield-runtime-v1" && caps.Protocol != "cyberfield-runtime-v1") || !caps.Apply || !caps.Destroy || !caps.Cleanup || !caps.SingleAPI || !caps.ClaimReplay || caps.CleanupReceiptProtocol != 1 || caps.RunErrorProtocol != 1 {
		return fmt.Errorf("sysbox does not support required sysfield runtime capabilities")
	}
	return nil
}
