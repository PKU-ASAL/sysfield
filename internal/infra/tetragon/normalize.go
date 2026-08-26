package tetragon

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/observation"
)

type tetragonRecord struct {
	Timestamp  string `json:"timestamp"`
	SessionID  string `json:"session_id"`
	SandboxID  string `json:"sandbox_id"`
	Generation int64  `json:"generation"`
	NodeID     string `json:"node_id"`
	Process    struct {
		PID    int    `json:"pid"`
		Comm   string `json:"comm"`
		Binary string `json:"binary"`
	} `json:"process"`
	Syscall struct {
		Name    string   `json:"name"`
		Args    []string `json:"args"`
		Return  int64    `json:"return"`
		Outcome string   `json:"outcome"`
	} `json:"syscall"`
}

func NormalizeTetragonEvent(raw []byte) (observation.SyscallEvent, error) {
	var record tetragonRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		return observation.SyscallEvent{}, fmt.Errorf("decode tetragon event: %w", err)
	}
	if record.Timestamp == "" || record.SessionID == "" || record.SandboxID == "" || record.Generation < 1 || record.Syscall.Name == "" {
		return observation.SyscallEvent{}, fmt.Errorf("invalid tetragon event")
	}
	timestamp, err := parseRFC3339(record.Timestamp)
	if err != nil {
		return observation.SyscallEvent{}, err
	}
	return observation.SyscallEvent{
		SessionID:  record.SessionID,
		SandboxID:  record.SandboxID,
		Generation: record.Generation,
		NodeID:     record.NodeID,
		PID:        record.Process.PID,
		Process:    firstNonEmpty(record.Process.Comm, record.Process.Binary),
		Syscall:    record.Syscall.Name,
		Arguments:  append([]string(nil), record.Syscall.Args...),
		ReturnCode: record.Syscall.Return,
		Outcome:    record.Syscall.Outcome,
		Timestamp:  timestamp,
		Raw:        append(json.RawMessage(nil), raw...),
	}, nil
}

func parseRFC3339(value string) (time.Time, error) {
	timestamp, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("decode tetragon event timestamp: %w", err)
	}
	return timestamp.UTC(), nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
