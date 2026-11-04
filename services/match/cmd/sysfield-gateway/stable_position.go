package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
)

type groupRecord struct {
	labels map[string]string
	key    string
	pair   []string
}

func earliestStamp(page logPage) (int64, bool) {
	var earliest int64
	found := false
	for _, stream := range page.Data.Result {
		for _, pair := range stream.Values {
			if len(pair) != 2 {
				continue
			}
			n, e := strconv.ParseInt(pair[0], 10, 64)
			if e != nil {
				continue
			}
			if !found || n < earliest {
				earliest = n
				found = true
			}
		}
	}
	return earliest, found
}
func canonicalGroup(page logPage, stamp int64) ([]groupRecord, string, error) {
	records := []groupRecord{}
	for _, stream := range page.Data.Result {
		labels, _ := json.Marshal(stream.Stream)
		for _, pair := range stream.Values {
			if len(pair) != 2 || pair[0] != strconv.FormatInt(stamp, 10) {
				return nil, "", errors.New("invalid group timestamp")
			}
			records = append(records, groupRecord{stream.Stream, string(labels), pair})
		}
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].key != records[j].key {
			return records[i].key < records[j].key
		}
		return records[i].pair[1] < records[j].pair[1]
	})
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	for _, r := range records {
		if e := encoder.Encode([]string{r.key, r.pair[0], r.pair[1]}); e != nil {
			return nil, "", e
		}
	}
	return records, hex.EncodeToString(hash.Sum(nil)), nil
}
func (h *handler) serveTimestampGroup(ctx context.Context, w http.ResponseWriter, cursor pageCursor, stamp int64) {
	page, _, e := fetchObservationBounded(ctx, h.client, h.lokiURL, cursor.Topology, cursor.EventType, stamp, stamp+1, 4999, 16<<20, cursor.Tenant)
	if errors.Is(e, errPageBudget) {
		writeError(w, 422, errors.New("timestamp group exceeds 4999 records or 16 MiB"))
		return
	}
	if e != nil {
		writeError(w, 502, errors.New("observation group unavailable or malformed"))
		return
	}
	records, digest, e := canonicalGroup(page, stamp)
	if e != nil {
		writeError(w, 502, e)
		return
	}
	if cursor.GroupHash != "" && (digest != cursor.GroupHash || cursor.Offset >= len(records)) {
		writeError(w, 409, errors.New("observation timestamp group changed; restart traversal"))
		return
	}
	if len(records) == 0 {
		writeError(w, 409, errors.New("observation timestamp group disappeared; restart traversal"))
		return
	}
	result := logPage{Status: "success"}
	result.Data.ResultType = "streams"
	result.Data.Result = []logStream{}
	offset := cursor.Offset
	used := 0
	for offset < len(records) && offset-cursor.Offset < cursor.Limit {
		r := records[offset]
		one := logStream{Stream: r.labels, Values: [][]string{r.pair}}
		encoded, _ := json.Marshal(one)
		if used+len(encoded)+1 > pageBytes-4096 {
			break
		}
		if len(result.Data.Result) > 0 {
			last := &result.Data.Result[len(result.Data.Result)-1]
			labels, _ := json.Marshal(last.Stream)
			if string(labels) == r.key {
				last.Values = append(last.Values, r.pair)
			} else {
				result.Data.Result = append(result.Data.Result, one)
			}
		} else {
			result.Data.Result = append(result.Data.Result, one)
		}
		used += len(encoded) + 1
		offset++
	}
	if offset == cursor.Offset {
		writeError(w, 422, errors.New("single observation record exceeds page budget"))
		return
	}
	info := &pageInfo{Start: strconv.FormatInt(stamp, 10), End: strconv.FormatInt(stamp+1, 10)}
	if offset < len(records) {
		cursor.Next = stamp
		cursor.GroupHash = digest
		cursor.Offset = offset
		info.HasMore = true
	} else {
		cursor.Next = stamp + 1
		cursor.GroupHash = ""
		cursor.Offset = 0
		info.HasMore = cursor.Next < cursor.End
	}
	if info.HasMore {
		info.NextCursor = encodeCursor(h.cursorKey, cursor)
	}
	result.Pagination = info
	body, e := json.Marshal(result)
	if e != nil || len(body) > pageBytes {
		writeError(w, 502, errors.New("observation response exceeds budget"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// Loki's forward limit applies across streams. Keep only complete timestamp
// groups preceding the first excluded occurrence; the boundary is retried.
func completePrefix(page logPage, limit int) (logPage, int64, bool) {
	times := []int64{}
	for _, stream := range page.Data.Result {
		for _, pair := range stream.Values {
			n, e := strconv.ParseInt(pair[0], 10, 64)
			if e != nil {
				return logPage{}, 0, false
			}
			times = append(times, n)
		}
	}
	if len(times) <= limit {
		return logPage{}, 0, false
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	boundary := times[limit]
	out := logPage{Status: "success"}
	out.Data.ResultType = "streams"
	out.Data.Result = []logStream{}
	count := 0
	for _, stream := range page.Data.Result {
		values := [][]string{}
		for _, pair := range stream.Values {
			n, _ := strconv.ParseInt(pair[0], 10, 64)
			if n < boundary {
				values = append(values, pair)
				count++
			}
		}
		if len(values) > 0 {
			out.Data.Result = append(out.Data.Result, logStream{Stream: stream.Stream, Values: values})
		}
	}
	return out, boundary, count > 0
}
