package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
)

type ResourceUsage struct {
	HostID           string   `json:"host_id"`
	CampaignID       string   `json:"campaign_id"`
	TeamID           string   `json:"team_id"`
	AssignmentID     string   `json:"assignment_id"`
	Generation       string   `json:"generation"`
	Node             string   `json:"node"`
	ContainerID      string   `json:"container_id"`
	CPUCores         *float64 `json:"cpu_cores"`
	MemoryBytes      *float64 `json:"memory_bytes"`
	MemoryLimitBytes *float64 `json:"memory_limit_bytes"`
	SampleSuccess    bool     `json:"sample_success"`
}

func (c *Prometheus) Usage(ctx context.Context, campaignID string) ([]ResourceUsage, error) {
	selector := "{job=\"resource-exporter\""
	if campaignID != "" {
		selector += ",campaign_id=" + strconv.Quote(campaignID)
	}
	selector += "}"
	rows := map[string]*ResourceUsage{}
	for _, metric := range []string{"sample_success", "cpu_seconds_total", "memory_bytes", "memory_limit_bytes"} {
		query := "cyberfield_resource_" + metric + selector
		if metric == "cpu_seconds_total" {
			query = "rate(" + query + "[5m])"
		}
		req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/v1/query?query="+url.QueryEscape(query), nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		var body struct {
			Status string
			Data   struct {
				Result []struct {
					Metric map[string]string
					Value  []json.RawMessage
				}
			}
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&body)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 || body.Status != "success" {
			return nil, fmt.Errorf("resource metrics unavailable")
		}
		for _, r := range body.Data.Result {
			if len(r.Value) != 2 {
				continue
			}
			var raw string
			if json.Unmarshal(r.Value[1], &raw) != nil {
				continue
			}
			value, err := strconv.ParseFloat(raw, 64)
			if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			m := r.Metric
			key := m["host_id"] + "/" + m["assignment_id"] + "/" + m["generation"] + "/" + m["container_id"]
			row := rows[key]
			if row == nil {
				row = &ResourceUsage{HostID: m["host_id"], CampaignID: m["campaign_id"], TeamID: m["team_id"], AssignmentID: m["assignment_id"], Generation: m["generation"], Node: m["node"], ContainerID: m["container_id"]}
				rows[key] = row
			}
			switch metric {
			case "sample_success":
				row.SampleSuccess = value == 1
			case "cpu_seconds_total":
				row.CPUCores = &value
			case "memory_bytes":
				row.MemoryBytes = &value
			case "memory_limit_bytes":
				row.MemoryLimitBytes = &value
			}
		}
	}
	out := []ResourceUsage{}
	for _, r := range rows {
		if !r.SampleSuccess {
			r.CPUCores = nil
			r.MemoryBytes = nil
			r.MemoryLimitBytes = nil
		}
		out = append(out, *r)
	}
	return out, nil
}
