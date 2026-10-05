// Command cyberfield-obs routes a stream of Tetragon syscall events into
// per-topology observation files, keyed by the sysbox.topology Docker label. It
// is observation infrastructure: it knows only the sysbox.topology label and
// never mentions assignment or scenario — the same competition-blind discipline
// as cmd/cyberfield-wg. The archive is keyed by that topology, the only identity
// the stream carries; it deliberately does not derive a campaign from the name.
// Topology names are cf-<campaign_id>-<team_id>-<revision-short>-g<N>, and the
// boundary between campaign and team is not recoverable from the string alone
// (both may contain hyphens), so any parse invents an attribution. Attribution
// by campaign belongs to a competition-aware consumer, which can read it from
// the platform's database.
//
// Events arrive on stdin as one JSON object per line (e.g.
// `tetra getevents -o json` or a Tetragon file exporter). Each event's
// container id is resolved through `docker inspect` back to its
// sysbox.topology label, and the raw line is appended to
// <base>/observations/<topology>/events.jsonl. Events with no
// sysbox.topology label (host processes and non-sysbox containers) and those
// whose topology lacks cyberfield's cf- prefix (sysbox's own sandbox examples)
// are dropped, not stored.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const topologyLabel = "sysbox.topology"

func main() {
	base := flag.String("base", defaultBase(), "campaign event root directory")
	lokiURL := flag.String("loki-url", os.Getenv("CYBERFIELD_LOKI_URL"), "Loki push URL (empty disables Loki)")
	flag.Parse()

	r := newRouter(*base)
	if err := r.run(os.Stdin, newLokiSink(*lokiURL)); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfield-obs:", err)
		os.Exit(1)
	}
}

// defaultBase resolves the event root: CYBERFIELD_OBS_DIR wins, otherwise it is
// derived as $CYBERFIELD_DATA_DIR/campaigns, falling back to /var/log/sysbox
// when neither is set (the pre-data-model default).
func defaultBase() string {
	if d := os.Getenv("CYBERFIELD_OBS_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("CYBERFIELD_DATA_DIR"); d != "" {
		return filepath.Join(d, "campaigns")
	}
	return "/var/log/sysbox"
}

// ── Loki sink ────────────────────────────────────────────────────────────────
// obs 事件除了写 events.jsonl（冷归档），还可推送到 Loki 作为查询入口。
// CYBERFIELD_LOKI_URL 为空时（默认）不启用，纯文件 sink 照常工作。

// lokiPush is the body of Loki's POST /loki/api/v1/push.
type lokiPush struct {
	Streams []lokiStream `json:"streams"`
}

type lokiStream struct {
	Stream map[string]string `json:"stream"`
	Values [][2]string       `json:"values"` // [unix_nano, line]
}

// lokiSink batches events per stream and pushes them to Loki on a size
// threshold. A nil *lokiSink is a no-op so the file sink alone still works.
type lokiSink struct {
	url    string
	client *http.Client

	mu      sync.Mutex
	entries []lokiEntry
}

type lokiEntry struct {
	labels    map[string]string
	timestamp string // unix nano, string form
	line      string
}

func newLokiSink(url string) *lokiSink {
	if url == "" {
		return nil
	}
	s := &lokiSink{url: url, client: &http.Client{Timeout: 10 * time.Second}}
	go s.flushLoop()
	return s
}

// flushLoop drains the batch on a fixed cadence so a long-running consumer
// with a low event rate still pushes promptly — not only when the batch fills.
func (s *lokiSink) flushLoop() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for range t.C {
		s.flush()
	}
}

const lokiBatchSize = 256

func (s *lokiSink) add(topology, line string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = append(s.entries, lokiEntry{
		labels: map[string]string{
			"topology":   topology,
			"event_type": eventType(line),
		},
		timestamp: eventTimestamp(line),
		line:      line,
	})
	flush := len(s.entries) >= lokiBatchSize
	s.mu.Unlock()
	if flush {
		s.flush()
	}
}

// flush groups the pending entries by their label set and POSTs one push body.
// Failures are logged and the batch is dropped — Loki is the query convenience,
// not the durability store (events.jsonl is).
func (s *lokiSink) flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	entries := s.entries
	s.entries = nil
	s.mu.Unlock()
	if len(entries) == 0 {
		return
	}

	byKey := map[string]*lokiStream{}
	order := make([]string, 0, len(entries))
	for _, e := range entries {
		key := labelKey(e.labels)
		st, ok := byKey[key]
		if !ok {
			st = &lokiStream{Stream: e.labels}
			byKey[key] = st
			order = append(order, key)
		}
		st.Values = append(st.Values, [2]string{e.timestamp, e.line})
	}
	payload := lokiPush{Streams: make([]lokiStream, 0, len(order))}
	for _, key := range order {
		payload.Streams = append(payload.Streams, *byKey[key])
	}

	body, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(os.Stderr, "loki: marshal push: %v\n", err)
		return
	}
	req, err := http.NewRequest(http.MethodPost, s.url, bytes.NewReader(body))
	if err != nil {
		fmt.Fprintf(os.Stderr, "loki: build request: %v\n", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "loki: push: %v\n", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		fmt.Fprintf(os.Stderr, "loki: push status %d\n", resp.StatusCode)
	}
}

func labelKey(labels map[string]string) string {
	// Both labels are low-cardinality and their order is fixed by construction,
	// so joining them is a stable stream key.
	return labels["topology"] + "\x00" + labels["event_type"]
}

// eventEnvelopeFields are the top-level keys Tetragon wraps around every event:
// metadata, not event types. An event's type is the single remaining key.
//
// A new envelope field must be added here. Without it an event would carry two
// candidates and eventType answers "unknown" — which is the deliberate
// trade: previously it returned whichever key a Go map iteration happened to
// reach first, so the same event produced different event_type labels (and
// different Loki stream keys) from one run to the next.
var eventEnvelopeFields = []string{"time", "node_name", "cluster_name"}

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

// router holds the per-topology writers and the container-id → topology cache.
type router struct {
	base string

	mu      sync.Mutex
	cache   map[string]string
	writers map[string]*bufio.Writer
	files   map[string]*os.File
}

func newRouter(base string) *router {
	return &router{
		base:    base,
		cache:   map[string]string{},
		writers: map[string]*bufio.Writer{},
		files:   map[string]*os.File{},
	}
}

func (r *router) run(in io.Reader, loki *lokiSink) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 1024*1024), 64*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		id := containerID(line)
		topology := r.topologyFor(id)
		if topology == "" {
			// 无 docker 字段（或反查不到）→ 回退 pid → cgroup（sysbox 容器）。
			topology = r.topologyForPID(line)
		}
		if topology == "" {
			// 无 sysbox.topology label 的事件（宿主机进程等）直接丢弃：
			// 观测只采集 sysbox 启动的赛题节点事件，不存宿主机噪声。
			continue
		}
		if !strings.HasPrefix(topology, "cf-") {
			// 非 cyberfield 管理的拓扑（sysbox 自己的 sandbox 示例等）丢弃：
			// 观测只采集 cyberfield 的 cf- 前缀赛题节点，不收 sysbox 自身拓扑。
			continue
		}
		if err := r.append(topology, line); err != nil {
			return err
		}
		if loki != nil {
			loki.add(topology, line)
		}
	}
	if loki != nil {
		loki.flush()
	}
	return scanner.Err()
}

// containerID extracts the container id from a Tetragon event. Tetragon's
// field name varies by version (process.docker on plain Docker, process.pod
// on Kubernetes), so we search the event for the first string that looks like
// a Docker container id (64 hex chars, or Tetragon's truncated form).
func containerID(line string) string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return ""
	}
	return findContainerID(doc)
}

func findContainerID(v any) string {
	switch val := v.(type) {
	case map[string]any:
		for _, key := range []string{"docker", "container_id", "cid"} {
			if s, ok := val[key].(string); ok && len(s) >= 12 && isHex(s) {
				return s
			}
		}
		for _, child := range val {
			if id := findContainerID(child); id != "" {
				return id
			}
		}
	case []any:
		for _, child := range val {
			if id := findContainerID(child); id != "" {
				return id
			}
		}
	}
	return ""
}

func isHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// processPID extracts a process pid from a Tetragon event (the host pid, since
// Tetragon runs with --pid=host). Used to reverse-look-up the container via
// /proc/<pid>/cgroup when the docker field is unusable (sysbox containers).
func processPID(line string) string {
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return ""
	}
	return findPID(doc)
}

func findPID(v any) string {
	switch val := v.(type) {
	case map[string]any:
		if p, ok := val["pid"].(float64); ok && p > 0 {
			return strconv.Itoa(int(p))
		}
		for _, child := range val {
			if pid := findPID(child); pid != "" {
				return pid
			}
		}
	case []any:
		for _, child := range val {
			if pid := findPID(child); pid != "" {
				return pid
			}
		}
	}
	return ""
}

// pidToContainerID reverse-looks-up a host pid's container id from its cgroup
// path, /system.slice/docker-<id>.scope for Docker-managed containers. This is
// the reliable path for sysbox containers, whose process.docker field is the
// *inner* system container id rather than the outer Docker id that carries the
// sysbox.topology label.
func pidToContainerID(pid string) string {
	data, err := os.ReadFile(filepath.Join("/proc", pid, "cgroup"))
	if err != nil {
		return ""
	}
	re := regexp.MustCompile(`docker-([0-9a-f]{12,64})\.scope`)
	m := re.FindStringSubmatch(string(data))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// topologyFor resolves a container id to its sysbox.topology label, cached so
// a destroyed container only costs one failed docker inspect.
func (r *router) topologyFor(id string) string {
	if id == "" {
		return ""
	}

	r.mu.Lock()
	if t, ok := r.cache[id]; ok {
		r.mu.Unlock()
		return t
	}
	r.mu.Unlock()

	t := dockerTopology(id)

	r.mu.Lock()
	r.cache[id] = t
	r.mu.Unlock()
	return t
}

func dockerTopology(id string) string {
	// 用 index 访问带点的 label key（sysbox.topology）：Go 模板里 {{.Config.Labels.sysbox.topology}}
	// 会把 .sysbox.topology 解析成嵌套字段，返回 <no value>。
	out, err := exec.Command("docker", "inspect", id, "-f", `{{index .Config.Labels "sysbox.topology"}}`).Output()
	if err != nil {
		return ""
	}
	t := strings.TrimSpace(string(out))
	if t == "" || t == "<no value>" {
		return ""
	}
	return t
}

// topologyForPID resolves an event's topology by pid → cgroup → outer docker
// container id → docker inspect. It is the sysbox-compatible fallback used when
// the docker-field reverse-look-up comes up empty.
func (r *router) topologyForPID(line string) string {
	pid := processPID(line)
	if pid == "" {
		return ""
	}
	cid := pidToContainerID(pid)
	if cid == "" {
		return ""
	}
	return r.topologyFor(cid)
}

// append writes one raw event line to <base>/observations/<topology>/events.jsonl.
func (r *router) append(topology, line string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, ok := r.writers[topology]
	if !ok {
		dir := filepath.Join(r.base, "observations", topology)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", dir, err)
		}
		f, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return fmt.Errorf("open %s: %w", filepath.Join(dir, "events.jsonl"), err)
		}
		w = bufio.NewWriter(f)
		r.writers[topology] = w
		r.files[topology] = f
	}
	if _, err := w.WriteString(line + "\n"); err != nil {
		return err
	}
	return w.Flush()
}
