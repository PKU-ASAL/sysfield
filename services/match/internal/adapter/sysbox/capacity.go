package sysbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

// ErrRoomUnknown means the runtime could not say how much room it has: it predates the capacity reading, has no
// fresh inventory, or did not answer. It is not "full" and not "unavailable": placement keeps such a worker as a
// candidate and leaves the decision to the runtime's own admission.
var ErrRoomUnknown = errors.New("sysbox: the runtime does not state its remaining capacity")

type capacityAmounts struct {
	CPUMillis   int64 `json:"cpu_millis"`
	MemoryBytes int64 `json:"memory_bytes"`
}

// Capacity reads GET /v1/agents/{agent}/capacity: the room the agent's host has left, from the ledger admission
// itself uses. It is a reading and reserves nothing.
func (c *Client) Capacity(ctx context.Context, agent string) (placement.Room, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := c.request(ctx, http.MethodGet, &url.URL{Path: "/v1/agents/" + agent + "/capacity"}, nil)
	if err != nil {
		return placement.Room{}, ErrRoomUnknown
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return placement.Room{}, fmt.Errorf("%w: %v", ErrRoomUnknown, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return placement.Room{}, fmt.Errorf("%w: HTTP %d", ErrRoomUnknown, resp.StatusCode)
	}
	var view struct {
		Total     capacityAmounts `json:"total"`
		Remaining capacityAmounts `json:"remaining"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&view) != nil || view.Total.CPUMillis <= 0 || view.Total.MemoryBytes <= 0 {
		return placement.Room{}, fmt.Errorf("%w: invalid reading", ErrRoomUnknown)
	}
	return placement.Room{CPUMillis: view.Remaining.CPUMillis, TotalCPUMillis: view.Total.CPUMillis,
		MemoryBytes: view.Remaining.MemoryBytes, TotalMemoryBytes: view.Total.MemoryBytes}, nil
}
