package main

import (
	"encoding/json"
	"slices"
	"strconv"
	"time"
)

// eventEnvelopeFields are the top-level keys Tetragon wraps around every event:
// metadata, not event types. An event's type is the single remaining key.
//
// A new envelope field must be added here. Without it an event would carry two
// candidates and eventType answers "unknown" — which is the deliberate
// trade: previously it returned whichever key a Go map iteration happened to
// reach first, so the same event produced different event_type labels (and
// different Loki stream keys) from one run to the next.
var eventEnvelopeFields = []string{"time", "node_name", "cluster_name", "event_id"}

// eventType returns the event's top-level JSON key (process_exec, process_exit,
// file_*, network_*, ...) — the "type" Loki indexes as a label.
func eventType(line string) string {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return "unknown"
	}
	found := ""
	for k := range doc {
		if slices.Contains(eventEnvelopeFields, k) {
			continue
		}
		if found != "" {
			// Two non-envelope keys: one of them is an envelope field this build
			// does not know, and picking either would mislabel the event.
			return "unknown"
		}
		found = k
	}
	if found == "" {
		return "unknown"
	}
	return found
}

// eventTimestamp returns the event's time as a unix-nano string, falling back
// to "now" when the event carries no parseable timestamp.
func eventTimestamp(line string) string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return nowNano()
	}
	if t, ok := doc["time"].(string); ok {
		if parsed, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return strconv.FormatInt(parsed.UnixNano(), 10)
		}
	}
	return nowNano()
}

func nowNano() string {
	return strconv.FormatInt(time.Now().UnixNano(), 10)
}
