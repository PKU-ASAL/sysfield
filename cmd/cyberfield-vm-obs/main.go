// Command cyberfield-vm-obs collects bounded Windows ETW exports through
// Sysbox and submits them to Tetragon's canonical observation writer.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const (
	observerName      = "cyberfield-vm-observer"
	maxAPIResponse    = 4 << 20
	maxGuestResponse  = 72 << 20
	maxIngestBatch    = 256
	maxIngestBatchRaw = 900 << 10
	windowsRawBatchLimit = 5000
	windowsCollector  = `C:\Program Files\SysArmor\sysarmor-windows-etw.exe`
	windowsRawDir     = `C:\ProgramData\SysArmor\Agent\raw-etw`
)

type vmObserver struct {
	sysboxURL    *url.URL
	user         string
	roles        string
	sysboxToken  string
	archiveToken string
	stateDir     string
	client       *http.Client
	interval     time.Duration
	logger       *slog.Logger
}

type vmTarget struct{ topology, node string }

type windowsGuestExecution struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Err    string `json:"error"`
	Result struct {
		ExitCode  int    `json:"exit_code"`
		Stdout    string `json:"stdout"`
		Stderr    string `json:"stderr"`
		Truncated bool   `json:"truncated"`
		Encoding  string `json:"encoding"`
	} `json:"result"`
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfield-vm-obs:", err)
		os.Exit(1)
	}
}

func run() error {
	base := strings.TrimSpace(os.Getenv("SYSBOX_URL"))
	if base == "" {
		base = "http://sysbox-api:9876"
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("invalid Sysbox URL")
	}
	stateDir := strings.TrimSpace(os.Getenv("CYBERFIELD_VM_OBS_STATE_DIR"))
	if stateDir == "" {
		return fmt.Errorf("CYBERFIELD_VM_OBS_STATE_DIR is required")
	}
	archiveToken, err := readToken(os.Getenv("CYBERFIELD_OBSERVATION_INGEST_TOKEN_FILE"))
	if err != nil {
		return fmt.Errorf("observation ingest identity unavailable")
	}
	archiveURL := strings.TrimSpace(os.Getenv("CYBERFIELD_OBSERVATION_SOURCE_URL"))
	if archiveURL == "" {
		archiveURL = "http://tetragon:2113"
	}
	if _, err := url.ParseRequestURI(archiveURL); err != nil {
		return fmt.Errorf("invalid observation source URL")
	}
	interval := 2 * time.Second
	if raw := strings.TrimSpace(os.Getenv("CYBERFIELD_VM_OBS_DISCOVERY_INTERVAL")); raw != "" {
		interval, err = time.ParseDuration(raw)
		if err != nil || interval < time.Second {
			return fmt.Errorf("CYBERFIELD_VM_OBS_DISCOVERY_INTERVAL must be at least 1s")
		}
	}
	o := &vmObserver{
		sysboxURL:    u,
		user:         envOr("CYBERFIELD_VM_OBS_USER", observerName),
		roles:        envOr("CYBERFIELD_VM_OBS_ROLES", "admin"),
		sysboxToken:  strings.TrimSpace(os.Getenv("SYSBOX_API_TOKEN")),
		archiveToken: archiveToken,
		stateDir:     stateDir,
		client:       &http.Client{Timeout: 90 * time.Second},
		interval:     interval,
		logger:       slog.New(slog.NewTextHandler(os.Stderr, nil)),
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return o.run(ctx, archiveURL)
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func readToken(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("token file is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(b))
	if len(token) < 32 || !strings.HasPrefix(token, "cf_internal_") {
		return "", fmt.Errorf("invalid token")
	}
	return token, nil
}

func (o *vmObserver) run(ctx context.Context, archiveURL string) error {
	active := map[string]context.CancelFunc{}
	var wg sync.WaitGroup
	scan := func() {
		desired, err := o.discover(ctx)
		if err != nil {
			o.logger.Warn("Windows VM discovery failed", "error", err)
			return
		}
		for key, target := range desired {
			if _, ok := active[key]; ok {
				continue
			}
			watchCtx, stop := context.WithCancel(ctx)
			active[key] = stop
			wg.Add(1)
			go func(t vmTarget) { defer wg.Done(); o.watchWindowsNode(watchCtx, t, archiveURL) }(target)
		}
		for key, stop := range active {
			if _, ok := desired[key]; !ok {
				stop()
				delete(active, key)
			}
		}
	}
	scan()
	ticker := time.NewTicker(o.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			for _, stop := range active {
				stop()
			}
			wg.Wait()
			return nil
		case <-ticker.C:
			scan()
		}
	}
}

func (t vmTarget) key() string { return t.topology + "\x00" + t.node }

func (o *vmObserver) discover(ctx context.Context) (map[string]vmTarget, error) {
	var top struct {
		Topologies []struct {
			Name     string `json:"name"`
			HasState bool   `json:"has_state"`
		} `json:"topologies"`
	}
	if err := o.getJSON(ctx, "/v1/topologies", &top); err != nil {
		return nil, err
	}
	out := map[string]vmTarget{}
	for _, topology := range top.Topologies {
		if !topology.HasState || !strings.HasPrefix(topology.Name, "cf-") {
			continue
		}
		var nodes struct {
			Nodes []struct {
				Name              string `json:"name"`
				Provider          string `json:"provider"`
				GuestFamily       string `json:"guest_family"`
				ObservationSource string `json:"observation_source"`
			} `json:"nodes"`
		}
		path := "/v1/topologies/" + url.PathEscape(topology.Name) + "/nodes"
		if err := o.getJSON(ctx, path, &nodes); err != nil {
			if errors.Is(err, errNotFound) {
				continue
			}
			return nil, err
		}
		for _, node := range nodes.Nodes {
			if strings.EqualFold(node.Provider, "libvirt") && strings.EqualFold(node.GuestFamily, "windows") && strings.EqualFold(node.ObservationSource, "etw") {
				target := vmTarget{topology: topology.Name, node: node.Name}
				out[target.key()] = target
			}
		}
	}
	return out, nil
}

var errNotFound = errors.New("Sysbox resource not found")

func (o *vmObserver) endpoint(path string) string {
	u := *o.sysboxURL
	u.Path = strings.TrimRight(u.Path, "/") + path
	return u.String()
}

func (o *vmObserver) setIdentity(r *http.Request) {
	r.Header.Set("X-Sysbox-User", o.user)
	r.Header.Set("X-Sysbox-Roles", o.roles)
	if o.sysboxToken != "" {
		r.Header.Set("Authorization", "Bearer "+o.sysboxToken)
	}
}

func (o *vmObserver) getJSON(ctx context.Context, path string, dst any) error {
	return o.getJSONWithLimit(ctx, path, dst, maxAPIResponse)
}

func (o *vmObserver) getJSONWithLimit(ctx context.Context, path string, dst any, limit int64) error {
	return o.getJSONWithLimitTimeout(ctx, path, dst, limit, 10*time.Second)
}

func (o *vmObserver) getJSONWithLimitTimeout(ctx context.Context, path string, dst any, limit int64, timeout time.Duration) error {
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := http.NewRequestWithContext(callCtx, http.MethodGet, o.endpoint(path), nil)
	if err != nil {
		return err
	}
	o.setIdentity(r)
	resp, err := o.client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Sysbox GET %s returned %s", path, resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, limit)).Decode(dst); err != nil {
		return fmt.Errorf("decode Sysbox response")
	}
	return nil
}

func (o *vmObserver) watchWindowsNode(ctx context.Context, target vmTarget, archiveURL string) {
	for ctx.Err() == nil {
		advanced, err := o.collectWindowsRaw(ctx, target, archiveURL)
		if err != nil && ctx.Err() == nil {
			o.logger.Warn("Windows ETW collection failed", "topology", target.topology, "node", target.node, "error", err)
		}
		delay := 5 * time.Second
		if err != nil {
			delay = 2 * time.Second
		} else if advanced {
			delay = 0
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (o *vmObserver) collectWindowsRaw(ctx context.Context, target vmTarget, archiveURL string) (bool, error) {
	cursorPath := o.windowsCursorPath(target)
	cursorBytes, err := os.ReadFile(cursorPath)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	cursor := strings.TrimSpace(string(cursorBytes))
	argv := []string{windowsCollector, "--export", "--packed", "--output-dir", windowsRawDir, "--limit", strconv.Itoa(windowsRawBatchLimit)}
	if cursor != "" {
		argv = append(argv, "--cursor", cursor)
	}
	output, err := o.windowsGuestCommand(ctx, target, argv)
	if err != nil {
		return false, err
	}
	var batch struct {
		Cursor    string `json:"cursor"`
		Gap       bool   `json:"gap"`
		Payload   string `json:"payload"`
		SHA256    string `json:"sha256"`
		LineCount int    `json:"line_count"`
	}
	if err := json.Unmarshal([]byte(output), &batch); err != nil {
		return false, fmt.Errorf("decode ETW export")
	}
	if batch.Gap {
		return false, fmt.Errorf("Windows ETW retention passed observer cursor")
	}
	lines, err := unpackWindowsRaw(batch.Payload, batch.SHA256, batch.LineCount)
	if err != nil {
		return false, err
	}
	if (len(lines) == 0) != (batch.Cursor == cursor) {
		return false, fmt.Errorf("ETW cursor does not match exported batch")
	}
	for _, line := range lines {
		var envelope struct {
			CollectorID string `json:"collector_id"`
			DataSource  string `json:"data_source"`
		}
		if json.Unmarshal([]byte(line), &envelope) != nil || envelope.CollectorID == "" || envelope.DataSource != "etw_windows" {
			return false, fmt.Errorf("invalid Windows ETW record")
		}
	}
	if len(lines) > 0 {
		if err := o.appendArchiveBatch(ctx, archiveURL, target.topology, lines); err != nil {
			return false, err
		}
	}
	if batch.Cursor != "" && batch.Cursor != cursor {
		if err := os.MkdirAll(filepath.Dir(cursorPath), 0o700); err != nil {
			return false, err
		}
		tmp := cursorPath + ".tmp"
		if err := os.WriteFile(tmp, []byte(batch.Cursor+"\n"), 0o600); err != nil {
			return false, err
		}
		if err := os.Rename(tmp, cursorPath); err != nil {
			return false, err
		}
	}
	return batch.Cursor != cursor, nil
}

func (o *vmObserver) appendArchiveBatch(ctx context.Context, archiveURL, topology string, lines []string) error {
	for start := 0; start < len(lines); {
		end, size := start, 0
		for end < len(lines) && end-start < maxIngestBatch {
			rowSize := len(lines[end]) + 1
			if rowSize > maxIngestBatchRaw {
				return fmt.Errorf("ETW record exceeds ingest batch limit")
			}
			if end > start && size+rowSize > maxIngestBatchRaw {
				break
			}
			size += rowSize
			end++
		}
		body, err := json.Marshal(struct {
			Topology string   `json:"topology"`
			Lines    []string `json:"lines"`
		}{topology, lines[start:end]})
		if err != nil {
			return fmt.Errorf("encode ETW batch")
		}
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		req, err := http.NewRequestWithContext(callCtx, http.MethodPost, strings.TrimRight(archiveURL, "/")+"/ingest/v1/windows-etw", bytes.NewReader(body))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+o.archiveToken)
		resp, err := o.client.Do(req)
		if err != nil {
			cancel()
			return err
		}
		response, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		cancel()
		if resp.StatusCode != http.StatusNoContent {
			return fmt.Errorf("Tetragon observation ingest returned %s: %s", resp.Status, strings.TrimSpace(string(response)))
		}
		start = end
	}
	return nil
}

func (o *vmObserver) windowsCursorPath(target vmTarget) string {
	digest := sha256.Sum256([]byte(target.topology + "\x00" + target.node))
	return filepath.Join(o.stateDir, "windows-etw-"+hex.EncodeToString(digest[:12])+".cursor")
}

func unpackWindowsRaw(payload, digest string, count int) ([]string, error) {
	if payload == "" && digest == "" && count == 0 {
		return nil, nil
	}
	if count < 1 || count > 1000000 || len(payload) > 48<<20 {
		return nil, fmt.Errorf("invalid Windows ETW packed export size")
	}
	packed, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, fmt.Errorf("decode Windows ETW packed export")
	}
	reader, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return nil, fmt.Errorf("open Windows ETW packed export")
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, 64<<20+1))
	if err != nil || len(raw) > 64<<20 || !utf8.Valid(raw) {
		return nil, fmt.Errorf("invalid Windows ETW packed export data")
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != digest || len(raw) == 0 || raw[len(raw)-1] != '\n' {
		return nil, fmt.Errorf("Windows ETW payload checksum or line boundary mismatch")
	}
	rows := bytes.Split(raw[:len(raw)-1], []byte{'\n'})
	if len(rows) != count {
		return nil, fmt.Errorf("Windows ETW line count mismatch")
	}
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = string(bytes.TrimSuffix(row, []byte{'\r'}))
	}
	return lines, nil
}

func (o *vmObserver) windowsGuestCommand(parent context.Context, target vmTarget, argv []string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 180*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"argv": argv, "timeout_seconds": 120, "output_limit_bytes": 48 << 20, "capture_via_file": true})
	path := "/v1/topologies/" + url.PathEscape(target.topology) + "/nodes/" + url.PathEscape(target.node) + "/executions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint(path), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	o.setIdentity(req)
	resp, err := o.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return "", fmt.Errorf("create Windows guest execution returned %s", resp.Status)
	}
	var execution windowsGuestExecution
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxGuestResponse)).Decode(&execution); err != nil {
		return "", fmt.Errorf("decode Windows guest execution")
	}
	if execution.ID == "" {
		return "", fmt.Errorf("Sysbox returned empty guest execution id")
	}
	for {
		if err := o.getJSONWithLimitTimeout(ctx, "/v1/executions/"+url.PathEscape(execution.ID), &execution, maxGuestResponse, 60*time.Second); err != nil {
			return "", err
		}
		switch execution.Status {
		case "completed":
			if execution.Result.Encoding == "base64" {
				out, outErr := base64.StdEncoding.DecodeString(execution.Result.Stdout)
				errOut, errErr := base64.StdEncoding.DecodeString(execution.Result.Stderr)
				if outErr != nil || errErr != nil {
					return "", fmt.Errorf("decode Windows guest output")
				}
				execution.Result.Stdout, execution.Result.Stderr = string(out), string(errOut)
			} else if execution.Result.Encoding != "" {
				return "", fmt.Errorf("unsupported guest output encoding")
			}
			if execution.Result.ExitCode != 0 || execution.Result.Truncated {
				return "", fmt.Errorf("Windows guest export failed (exit=%d truncated=%t)", execution.Result.ExitCode, execution.Result.Truncated)
			}
			return execution.Result.Stdout, nil
		case "failed", "cancelled":
			return "", fmt.Errorf("Windows guest export %s", execution.Status)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
