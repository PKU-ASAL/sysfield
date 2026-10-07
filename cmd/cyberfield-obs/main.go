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
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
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
	"sync/atomic"
	"time"
)

const topologyLabel = "sysbox.topology"

func main() {
	listen := flag.String("listen", ":39893", "internal capture diagnostics address")
	base := flag.String("base", defaultBase(), "campaign event root directory")
	lokiURL := flag.String("loki-url", os.Getenv("CYBERFIELD_LOKI_URL"), "Loki push URL (empty disables Loki)")
	maxBytes := flag.Int64("max-file-bytes", 64<<20, "rotate event files at this size; archives are retained")
	totalBytes := flag.Int64("max-archive-bytes", 8<<30, "maximum retained JSONL bytes; refuse new capture without deleting evidence")
	maxOpen := flag.Int("max-open-files", 64, "maximum concurrently open topology files")
	flag.Parse()
	if *maxBytes <= 0 || *maxOpen <= 0 || *totalBytes <= 0 {
		fmt.Fprintln(os.Stderr, "file limits must be positive")
		os.Exit(2)
	}

	r := newRouter(*base)
	r.maxBytes, r.maxOpenFiles = *maxBytes, *maxOpen
	r.totalBytes = *totalBytes
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", r.metrics)
	go func() {
		if e := http.ListenAndServe(*listen, mux); e != nil {
			fmt.Fprintln(os.Stderr, "capture diagnostics unavailable:", e)
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if url := os.Getenv("CYBERFIELD_URL"); url != "" {
		go referenceLoop(ctx, *base, url, os.Getenv("CYBERFIELD_OBSERVATION_TOKEN_FILE"))
	}
	if *lokiURL != "" {
		delivery := newReplay(*base, *lokiURL)
		delivery.archiveLock = &r.mu
		go delivery.run(ctx)
	}
	if err := r.run(os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfield-obs:", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "cyberfield-obs: event stream ended; collector will restart")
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

// router holds the per-topology writers and the container-id → topology cache.
type router struct {
	base         string
	maxBytes     int64
	maxOpenFiles int
	totalBytes   int64

	mu        sync.Mutex
	cache     map[string]string
	archive   *observationarchive.Writer
	capturing atomic.Bool
	committed atomic.Uint64
	lagNanos  atomic.Int64
	lookup    func(string) (string, error)
}

func newRouter(base string) *router {
	return &router{
		base:         base,
		maxBytes:     64 << 20,
		maxOpenFiles: 64,
		totalBytes:   8 << 30,
		cache:        map[string]string{},
	}
}

func (r *router) run(in io.Reader) error {
	r.capturing.Store(true)
	defer r.capturing.Store(false)
	defer r.closeFiles()
	type scanned struct {
		line string
		err  error
	}
	input := make(chan scanned)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(make([]byte, 0, 1<<20), 64<<20)
		for scanner.Scan() {
			select {
			case input <- scanned{line: scanner.Text()}:
			case <-stop:
				return
			}
		}
		select {
		case input <- scanned{err: scanner.Err()}:
		case <-stop:
			return
		}
		close(input)
	}()
	batches := map[string][]string{}
	count, size := 0, 0
	flush := func() error {
		for topology, lines := range batches {
			if e := r.appendBatch(topology, lines); e != nil {
				return e
			}
		}
		batches = map[string][]string{}
		count, size = 0, 0
		return nil
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if e := flush(); e != nil {
				return e
			}
		case item, ok := <-input:
			if !ok {
				return flush()
			}
			if item.err != nil {
				if e := flush(); e != nil {
					return e
				}
				return item.err
			}
			line := item.line
			if strings.TrimSpace(line) == "" {
				continue
			}
			process := parseSubject(line)
			if process == nil {
				continue
			}
			topology := r.topologyFor(process.container())
			if topology == "" {
				topology = r.topologyForProcessPID(process)
			}
			if !strings.HasPrefix(topology, "cf-") {
				continue
			}
			if count > 0 && (count >= 256 || size+len(line)+1 > 1<<20) {
				if e := flush(); e != nil {
					return e
				}
			}
			batches[topology] = append(batches[topology], line)
			count++
			size += len(line) + 1
			if count >= 256 || size >= 1<<20 {
				if e := flush(); e != nil {
					return e
				}
			}
		}
	}
}

// containerID extracts the container id from a Tetragon event. Tetragon's
// field name may vary, but only the event subject process may provide identity.
type eventProcess struct {
	Docker      string `json:"docker"`
	ContainerID string `json:"container_id"`
	CID         string `json:"cid"`
	PID         int64  `json:"pid"`
	Namespaces  struct {
		PID struct {
			Inum uint64 `json:"inum"`
		} `json:"pid"`
	} `json:"namespaces"`
}

func parseSubject(line string) *eventProcess {
	var doc map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &doc) != nil {
		return nil
	}
	kind := ""
	for key := range doc {
		if slices.Contains(eventEnvelopeFields, key) {
			continue
		}
		if kind != "" {
			return nil
		}
		kind = key
	}
	if !strings.HasPrefix(kind, "process_") {
		return nil
	}
	var body struct {
		Process *eventProcess `json:"process"`
	}
	if json.Unmarshal(doc[kind], &body) != nil {
		return nil
	}
	return body.Process
}
func (p *eventProcess) container() string {
	if p == nil {
		return ""
	}
	for _, id := range []string{p.Docker, p.ContainerID, p.CID} {
		if len(id) >= 12 && len(id) <= 64 && isHex(id) {
			return id
		}
	}
	return ""
}
func containerID(line string) string { return parseSubject(line).container() }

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
	p := parseSubject(line)
	if p == nil || p.PID <= 0 {
		return ""
	}
	return strconv.FormatInt(p.PID, 10)
}

// pidToContainerID reverse-looks-up a host pid's container id from its cgroup
// path, /system.slice/docker-<id>.scope for Docker-managed containers. This is
// the reliable path for sysbox containers, whose process.docker field is the
// *inner* system container id rather than the outer Docker id that carries the
// sysbox.topology label.
func pidToContainerID(pid, namespace string) string {
	if namespace == "" {
		return ""
	}
	nsPath := filepath.Join(hostProc(), pid, "ns", "pid")
	actual, err := os.Readlink(nsPath)
	if err != nil || actual != "pid:["+namespace+"]" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(hostProc(), pid, "cgroup"))
	if err != nil {
		return ""
	}
	// Read identity again after cgroup to reject a process replacement racing us.
	if again, e := os.Readlink(nsPath); e != nil || again != actual {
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

	lookup := r.lookup
	if lookup == nil {
		lookup = dockerTopology
	}
	t, err := lookup(id)

	r.mu.Lock()
	if err == nil {
		r.cache[id] = t
	}
	r.mu.Unlock()
	return t
}

func dockerTopology(id string) (string, error) {
	// 用 index 访问带点的 label key（sysbox.topology）：Go 模板里 {{.Config.Labels.sysbox.topology}}
	// 会把 .sysbox.topology 解析成嵌套字段，返回 <no value>。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "inspect", "--type", "container", id, "-f", `{{index .Config.Labels "sysbox.topology"}}`).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && missingDockerObject(exit.Stderr) {
			return "", nil
		}
		return "", err
	}
	t := strings.TrimSpace(string(out))
	if t == "" || t == "<no value>" {
		return "", nil
	}
	return t, nil
}

// topologyForPID resolves an event's topology by pid → cgroup → outer docker
// container id → docker inspect. It is the sysbox-compatible fallback used when
// the docker-field reverse-look-up comes up empty.
func (r *router) topologyForPID(line string) string {
	return r.topologyForProcessPID(parseSubject(line))
}
func (r *router) topologyForProcessPID(p *eventProcess) string {
	if p == nil || p.PID <= 0 || p.Namespaces.PID.Inum == 0 {
		return ""
	}
	cid := pidToContainerID(strconv.FormatInt(p.PID, 10), strconv.FormatUint(p.Namespaces.PID.Inum, 10))
	if cid == "" {
		return ""
	}
	return r.topologyFor(cid)
}
func missingDockerObject(stderr []byte) bool {
	text := strings.TrimSpace(string(stderr))
	return strings.HasPrefix(text, "Error: No such object: ") || strings.HasPrefix(text, "Error: No such container: ") || strings.HasPrefix(text, "Error response from daemon: No such container: ")
}

func hostProc() string {
	if p := os.Getenv("CYBERFIELD_HOST_PROC"); p != "" {
		return p
	}
	return "/proc"
}
