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

// Resources reports measured host utilization only; missing exporters yield null.
func (c *Prometheus) Resources(ctx context.Context) (map[string]*float64, error) {
	queries := map[string]string{
		"cpu_percent":    `100 * (1 - avg(rate(node_cpu_seconds_total{mode="idle"}[5m])))`,
		"memory_percent": `100 * (1 - sum(node_memory_MemAvailable_bytes) / sum(node_memory_MemTotal_bytes))`,
		"sla_percent":    `100 * avg(avg_over_time(probe_success{job="blackbox"}[1h]))`,
	}
	out := make(map[string]*float64)
	for key, query := range queries {
		out[key] = nil
		req, err := http.NewRequestWithContext(ctx, "GET", c.baseURL+"/api/v1/query?query="+url.QueryEscape(query), nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		var payload struct {
			Status string
			Data   struct {
				Result []struct{ Value []json.RawMessage }
			}
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 || payload.Status != "success" {
			return nil, fmt.Errorf("metrics unavailable")
		}
		if len(payload.Data.Result) == 0 || len(payload.Data.Result[0].Value) != 2 {
			continue
		}
		var raw string
		if json.Unmarshal(payload.Data.Result[0].Value[1], &raw) != nil {
			continue
		}
		value, err := strconv.ParseFloat(raw, 64)
		if err == nil && !math.IsNaN(value) && !math.IsInf(value, 0) {
			out[key] = &value
		}
	}
	return out, nil
}
