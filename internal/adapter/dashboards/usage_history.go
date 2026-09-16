package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"time"
)

type UsagePoint struct {
	Timestamp    int64    `json:"timestamp"`
	CPU          *float64 `json:"cpu"`
	Memory       *float64 `json:"memory"`
	Nodes        *float64 `json:"nodes"`
	Environments *float64 `json:"environments"`
	Coverage     *float64 `json:"coverage"`
}
type PeakContributor struct {
	TeamID       string  `json:"team_id"`
	AssignmentID string  `json:"assignment_id"`
	Node         string  `json:"node"`
	CPU          float64 `json:"cpu"`
}
type UsageHistory struct {
	Contributors []PeakContributor `json:"contributors"`
	Points       []UsagePoint      `json:"points"`
	StepSeconds  int               `json:"step_seconds"`
}

func (c *Prometheus) UsageHistory(ctx context.Context, campaign, team, assignment string, start, end time.Time) (UsageHistory, error) {
	selector := `{job="resource-exporter"`
	for _, p := range [][2]string{{"campaign_id", campaign}, {"team_id", team}, {"assignment_id", assignment}} {
		if p[1] != "" {
			selector += "," + p[0] + "=" + strconv.Quote(p[1])
		}
	}
	selector += "}"
	success := "cyberfield_resource_sample_success" + selector
	healthy := "(" + success + " == 1)"
	queries := map[string]string{
		"cpu":          "sum(rate(cyberfield_resource_cpu_seconds_total" + selector + "[1m]) and " + healthy + ")",
		"memory":       "sum(cyberfield_resource_memory_bytes" + selector + " and " + healthy + ") / 1073741824",
		"nodes":        "count(" + healthy + ")",
		"environments": "count(count by (campaign_id, assignment_id, generation) (" + healthy + "))",
		"coverage":     "100 * sum(" + success + ") / count(" + success + ")",
	}
	out := UsageHistory{Points: []UsagePoint{}, StepSeconds: 30}
	points := map[int64]*UsagePoint{}
	for t := start.Unix(); t <= end.Unix(); t += 30 {
		points[t] = &UsagePoint{Timestamp: t}
	}
	for kind, query := range queries {
		params := url.Values{"query": {query}, "start": {strconv.FormatInt(start.Unix(), 10)}, "end": {strconv.FormatInt(end.Unix(), 10)}, "step": {"30s"}}
		req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/v1/query_range?"+params.Encode(), nil)
		if err != nil {
			return out, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return out, err
		}
		var payload queryRangeResponse
		err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&payload)
		resp.Body.Close()
		if err != nil {
			return out, err
		}
		if resp.StatusCode != 200 || payload.Status != "success" {
			return out, fmt.Errorf("resource history unavailable")
		}
		for _, series := range payload.Data.Result {
			for _, pair := range series.Values {
				if len(pair) != 2 {
					continue
				}
				ts, ok := pair[0].(float64)
				raw, valid := pair[1].(string)
				if !ok || !valid {
					continue
				}
				v, err := strconv.ParseFloat(raw, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					continue
				}
				p := points[int64(ts)]
				if p == nil {
					continue
				}
				switch kind {
				case "cpu":
					p.CPU = &v
				case "memory":
					p.Memory = &v
				case "nodes":
					p.Nodes = &v
				case "environments":
					p.Environments = &v
				case "coverage":
					p.Coverage = &v
				}
			}
		}
	}
	for _, p := range points {
		out.Points = append(out.Points, *p)
	}
	sort.Slice(out.Points, func(i, j int) bool { return out.Points[i].Timestamp < out.Points[j].Timestamp })
	// Attribute the observed CPU peak at that exact timestamp, not independent maxima.
	var peak *UsagePoint
	for i := range out.Points {
		p := &out.Points[i]
		if p.CPU != nil && (peak == nil || *p.CPU > *peak.CPU) {
			peak = p
		}
	}
	out.Contributors = []PeakContributor{}
	if peak != nil {
		q := "topk(10, rate(cyberfield_resource_cpu_seconds_total" + selector + "[1m]) and " + healthy + ")"
		params := url.Values{"query": {q}, "time": {strconv.FormatInt(peak.Timestamp, 10)}}
		req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/v1/query?"+params.Encode(), nil)
		if err != nil {
			return out, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return out, err
		}
		var payload struct {
			Status string
			Data   struct {
				Result []struct {
					Metric map[string]string
					Value  []json.RawMessage
				}
			}
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload)
		resp.Body.Close()
		if err != nil {
			return out, err
		}
		if resp.StatusCode != 200 || payload.Status != "success" {
			return out, fmt.Errorf("peak attribution unavailable")
		}
		for _, r := range payload.Data.Result {
			if len(r.Value) != 2 {
				continue
			}
			var raw string
			if json.Unmarshal(r.Value[1], &raw) != nil {
				continue
			}
			v, e := strconv.ParseFloat(raw, 64)
			if e != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			out.Contributors = append(out.Contributors, PeakContributor{TeamID: r.Metric["team_id"], AssignmentID: r.Metric["assignment_id"], Node: r.Metric["node"], CPU: v})
		}
	}
	return out, nil
}
