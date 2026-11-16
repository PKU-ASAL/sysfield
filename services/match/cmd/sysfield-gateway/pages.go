package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const pageBytes = 1 << 20

var errPageBudget = errors.New("observation page budget exceeded")

type pageCursor struct {
	Assignment, Topology, EventType, Tenant string
	Next, End                               int64
	Limit                                   int
	GroupHash                               string `json:",omitempty"`
	Offset                                  int    `json:",omitempty"`
}
type logStream struct {
	Stream map[string]string `json:"stream"`
	Values [][]string        `json:"values"`
}
type logPage struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string      `json:"resultType"`
		Result     []logStream `json:"result"`
	} `json:"data"`
	Pagination *pageInfo `json:"pagination,omitempty"`
}
type pageInfo struct {
	NextCursor string `json:"next_cursor,omitempty"`
	HasMore    bool   `json:"has_more"`
	Start      string `json:"start"`
	End        string `json:"end"`
}

func encodeCursor(key []byte, p pageCursor) string {
	b, _ := json.Marshal(p)
	mac := hmac.New(sha256.New, key)
	mac.Write(b)
	return base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func decodeCursor(key []byte, token string) (pageCursor, error) {
	var p pageCursor
	if len(token) > 2048 {
		return p, errors.New("invalid cursor")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return p, errors.New("invalid cursor")
	}
	b, e := base64.RawURLEncoding.DecodeString(parts[0])
	if e != nil {
		return p, e
	}
	sig, e := base64.RawURLEncoding.DecodeString(parts[1])
	if e != nil {
		return p, e
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(b)
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return p, errors.New("invalid cursor")
	}
	if e = json.Unmarshal(b, &p); e != nil {
		return p, e
	}
	if p.Next < 0 || p.End <= p.Next || p.End-p.Next > int64(24*time.Hour) || p.Limit < 1 || p.Limit > 200 {
		return p, errors.New("invalid cursor")
	}
	if (p.GroupHash == "" && p.Offset != 0) || (p.GroupHash != "" && (len(p.GroupHash) != 64 || p.Offset <= 0 || p.Offset >= 5000)) {
		return p, errors.New("invalid group position")
	}
	return p, nil
}
func fetchObservationPage(ctx context.Context, client *http.Client, base, topology, event string, start, end int64, limit int, tenant ...string) (logPage, int, error) {
	return fetchObservationBounded(ctx, client, base, topology, event, start, end, limit, pageBytes, tenant...)
}
func fetchObservationBounded(ctx context.Context, client *http.Client, base, topology, event string, start, end int64, limit, byteLimit int, tenant ...string) (logPage, int, error) {
	var p logPage
	labels := fmt.Sprintf(`topology=%q`, topology)
	if event != "" {
		labels += ", event_type=" + strconv.Quote(event)
	}
	q := url.Values{"query": {"{" + labels + "}"}, "start": {strconv.FormatInt(start, 10)}, "end": {strconv.FormatInt(end, 10)}, "direction": {"forward"}, "limit": {strconv.Itoa(limit + 1)}}
	req, e := http.NewRequestWithContext(ctx, "GET", base+"/loki/api/v1/query_range?"+q.Encode(), nil)
	if e != nil {
		return p, 0, e
	}
	if len(tenant) > 0 && tenant[0] != "" {
		req.Header.Set("X-Scope-OrgID", tenant[0])
	} else {
		req.Header.Set("X-Scope-OrgID", topology)
	}
	resp, e := client.Do(req)
	if e != nil {
		return p, 0, errors.New("observation upstream unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return p, 0, errors.New("observation upstream rejected query")
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, int64(byteLimit+1)))
	if e != nil {
		return p, 0, errors.New("observation upstream read failed")
	}
	if len(b) > byteLimit {
		p = logPage{}
		return p, 0, errPageBudget
	}
	if e = json.Unmarshal(b, &p); e != nil || p.Status != "success" || p.Data.ResultType != "streams" || p.Data.Result == nil {
		return p, 0, errors.New("invalid observation upstream response")
	}
	n := 0
	for _, stream := range p.Data.Result {
		if stream.Stream["topology"] != topology || (event != "" && stream.Stream["event_type"] != event) || stream.Values == nil {
			return p, 0, errors.New("observation upstream scope mismatch")
		}
		for _, pair := range stream.Values {
			if len(pair) != 2 {
				return p, 0, errors.New("invalid observation record")
			}
			stamp, e := strconv.ParseInt(pair[0], 10, 64)
			if e != nil || stamp < start || stamp >= end {
				return p, 0, errors.New("invalid observation timestamp")
			}
			n++
		}
	}
	if n > limit {
		return p, n, errPageBudget
	}
	return p, n, nil
}

// nextObservationStamp returns the timestamp of the earliest record in
// [start, end), probing with the same scoped query, tenant and safety budget
// as the timestamp-group fallback. found is false only when the range is
// verified empty; a record that cannot be read within the budget is an error,
// never an empty range.
func (h *handler) nextObservationStamp(ctx context.Context, topology, event string, start, end int64, tenant string) (int64, bool, error) {
	probe, _, err := fetchObservationBounded(ctx, h.client, h.lokiURL, topology, event, start, end, 1, 16<<20, tenant)
	if err != nil && !errors.Is(err, errPageBudget) {
		return 0, false, err
	}
	stamp, found := earliestStamp(probe)
	if !found && err != nil {
		return 0, false, err
	}
	return stamp, found, nil
}

func (h *handler) serveObservationPage(w http.ResponseWriter, r *http.Request, topology string, tenant ...string) {
	q := r.URL.Query()
	event := q.Get("event_type")
	if len(event) > 64 {
		writeError(w, 400, errors.New("invalid event_type"))
		return
	}
	for _, c := range event {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			writeError(w, 400, errors.New("invalid event_type"))
			return
		}
	}
	now := time.Now().UnixNano()
	selectedTenant := topology
	if len(tenant) > 0 && tenant[0] != "" {
		selectedTenant = tenant[0]
	}
	p := pageCursor{Assignment: r.PathValue("assignment_id"), Topology: topology, Tenant: selectedTenant, EventType: event, Next: now - int64(5*time.Minute), End: now, Limit: 100}
	if token := q.Get("cursor"); token != "" {
		decoded, e := decodeCursor(h.cursorKey, token)
		if e != nil || decoded.Assignment != p.Assignment || decoded.Topology != topology || decoded.Tenant != selectedTenant || decoded.EventType != event || q.Get("start") != "" || q.Get("end") != "" || q.Get("limit") != "" {
			writeError(w, 400, errors.New("invalid or mismatched cursor"))
			return
		}
		p = decoded
	} else {
		for _, field := range []string{"start", "end"} {
			if v := q.Get(field); v != "" {
				stamp, e := strconv.ParseInt(v, 10, 64)
				if e != nil || stamp < 0 {
					writeError(w, 400, errors.New("time must be nonnegative Unix nanoseconds"))
					return
				}
				if field == "start" {
					p.Next = stamp
				} else {
					p.End = stamp
				}
			}
		}
		if v := q.Get("limit"); v != "" {
			n, e := strconv.Atoi(v)
			if e != nil || n < 1 || n > 200 {
				writeError(w, 400, errors.New("limit must be 1 through 200"))
				return
			}
			p.Limit = n
		}
		if p.End <= p.Next || p.End-p.Next > int64(24*time.Hour) {
			writeError(w, 400, errors.New("time range must be at most 24 hours"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if p.GroupHash != "" {
		h.serveTimestampGroup(ctx, w, p, p.Next)
		return
	}
	end := p.End
	if end-p.Next > int64(time.Minute) {
		end = p.Next + int64(time.Minute)
	}
	page, count, e := fetchObservationPage(ctx, h.client, h.lokiURL, topology, event, p.Next, end, p.Limit, p.Tenant)
	if errors.Is(e, errPageBudget) {
		if prefix, boundary, ok := completePrefix(page, p.Limit); ok {
			page = prefix
			end = boundary
			e = nil
		}
	}
	if errors.Is(e, errPageBudget) {
		stamp, ok := earliestStamp(page)
		if !ok {
			probe, _, probeErr := fetchObservationBounded(ctx, h.client, h.lokiURL, topology, event, p.Next, end, 1, 16<<20, p.Tenant)
			if probeErr != nil && !errors.Is(probeErr, errPageBudget) {
				writeError(w, 502, errors.New("observation upstream unavailable"))
				return
			}
			stamp, ok = earliestStamp(probe)
		}
		if ok {
			h.serveTimestampGroup(ctx, w, p, stamp)
			return
		}
		writeError(w, 422, errors.New("record exceeds bounded group budget"))
		return
	}
	if e != nil {
		writeError(w, 502, errors.New("observation upstream unavailable or malformed"))
		return
	}
	next := end
	if count == 0 && end < p.End {
		// An empty minute does not prove the rest of the range is empty. Ask Loki
		// for the earliest remaining record and resume exactly there, so a long
		// quiet period between bursts neither exhausts the client's bounded
		// empty-page budget nor skips any record.
		var found bool
		next, found, e = h.nextObservationStamp(ctx, topology, event, end, p.End, p.Tenant)
		if errors.Is(e, errPageBudget) {
			writeError(w, 422, errors.New("record exceeds bounded group budget"))
			return
		}
		if e != nil {
			writeError(w, 502, errors.New("observation upstream unavailable or malformed"))
			return
		}
		if !found {
			next = p.End
		}
	}
	// [Start, End) is fully traversed: an empty page reports through the
	// verified-empty gap, so consecutive page windows still tile the range.
	info := &pageInfo{HasMore: next < p.End, Start: strconv.FormatInt(p.Next, 10), End: strconv.FormatInt(next, 10)}
	if info.HasMore {
		p.Next = next
		info.NextCursor = encodeCursor(h.cursorKey, p)
	}
	page.Pagination = info
	body, e := json.Marshal(page)
	if e != nil || len(body) > pageBytes+4096 {
		writeError(w, 502, errors.New("observation response budget exceeded"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
	return
}
