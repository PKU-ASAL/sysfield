package dashboards

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Sample is one blackbox probe result for a service: the probe's unix
// timestamp and whether the service was reachable (value "1").
type Sample struct {
	ResponseMS *float64
	T          int64
	Up         bool
}

// ProbeSeries is one service's reachability time series, labelled by the
// topology it belongs to and the service/node names from the scenario's
// sla.yaml.
type ProbeSeries struct {
	Topology string
	Service  string
	Node     string
	Samples  []Sample
}

// Prometheus is a minimal client for the probe_success metric behind the SLA
// view. It only knows the one query_range call the SLA dashboard needs; it does
// not grow into a general Prometheus client.
type Prometheus struct {
	baseURL string
	client  *http.Client
}

// NewPrometheus builds a Prometheus client against a base URL like
// "http://prometheus:9090".
func NewPrometheus(baseURL string) *Prometheus {
	return &Prometheus{
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

// queryRangeResponse is the Prometheus /api/v1/query_range wire shape, trimmed
// to the matrix result the SLA view reads.
type queryRangeResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][]any           `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

// ProbeSeries returns the reachability series for one campaign's external
// services over [start, end). campaignID selects a campaign by its topology
// prefix (cf-<campaign>-); an empty campaignID selects every blackbox probe.
// step is the sample spacing, normally the blackbox scrape interval (30s).
func (c *Prometheus) ProbeSeries(ctx context.Context, campaignID string, start, end time.Time, step time.Duration) ([]ProbeSeries, error) {
	query := `probe_success{job="blackbox"}`
	if campaignID != "" {
		// The trailing dash makes "l1" unambiguous against "l10": cf-l1-.* never
		// matches cf-l10-…. QuoteMeta is belt-and-suspenders; campaign ids are
		// [a-z0-9-] so nothing escapes in practice.
		query = fmt.Sprintf(`probe_success{job="blackbox",topology=~"cf-%s-.*"}`, regexp.QuoteMeta(campaignID))
	}

	params := url.Values{}
	params.Set("query", query)
	params.Set("start", strconv.FormatInt(start.Unix(), 10))
	params.Set("end", strconv.FormatInt(end.Unix(), 10))
	params.Set("step", strconv.Itoa(int(step.Seconds()))+"s")

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/query_range?"+params.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("dashboards: build query_range request: %w", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("dashboards: query_range: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dashboards: query_range: status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("dashboards: read query_range: %w", err)
	}
	var payload queryRangeResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("dashboards: decode query_range: %w", err)
	}
	if payload.Status != "success" {
		return nil, fmt.Errorf("dashboards: query_range: status %s", payload.Status)
	}

	// Fetch durations on the same evaluation grid and match the full target labels.
	params.Set("query", strings.Replace(query, "probe_success", "probe_duration_seconds", 1))
	durationReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/api/v1/query_range?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	durationResp, err := c.client.Do(durationReq)
	if err != nil {
		return nil, fmt.Errorf("dashboards: probe duration: %w", err)
	}
	defer durationResp.Body.Close()
	if durationResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("dashboards: probe duration status %d", durationResp.StatusCode)
	}
	var durations queryRangeResponse
	if err := json.NewDecoder(io.LimitReader(durationResp.Body, 8<<20)).Decode(&durations); err != nil {
		return nil, err
	}
	if durations.Status != "success" {
		return nil, fmt.Errorf("dashboards: probe duration query failed")
	}
	targetKey := func(labels map[string]string) string {
		copy := make(map[string]string, len(labels))
		for k, v := range labels {
			if k != "__name__" {
				copy[k] = v
			}
		}
		raw, _ := json.Marshal(copy)
		return string(raw)
	}
	latency := map[string]map[int64]float64{}
	for _, r := range durations.Data.Result {
		values := map[int64]float64{}
		for _, pair := range r.Values {
			if len(pair) != 2 {
				continue
			}
			ts, ok := pair[0].(float64)
			raw, valid := pair[1].(string)
			if !ok || !valid {
				continue
			}
			seconds, e := strconv.ParseFloat(raw, 64)
			if e == nil && !math.IsNaN(seconds) && !math.IsInf(seconds, 0) && seconds >= 0 {
				values[int64(ts)] = seconds * 1000
			}
		}
		latency[targetKey(r.Metric)] = values
	}

	series := make([]ProbeSeries, 0, len(payload.Data.Result))
	for _, r := range payload.Data.Result {
		samples := make([]Sample, 0, len(r.Values))
		for _, v := range r.Values {
			if len(v) != 2 {
				continue
			}
			ts, tsOK := v[0].(float64)
			val, valOK := v[1].(string)
			if !tsOK || !valOK {
				continue
			}
			sample := Sample{T: int64(ts), Up: val == "1"}
			if ms, ok := latency[targetKey(r.Metric)][int64(ts)]; ok && sample.Up {
				sample.ResponseMS = &ms
			}
			samples = append(samples, sample)
		}
		series = append(series, ProbeSeries{
			Topology: r.Metric["topology"],
			Service:  r.Metric["service"],
			Node:     r.Metric["node"],
			Samples:  samples,
		})
	}
	return series, nil
}
