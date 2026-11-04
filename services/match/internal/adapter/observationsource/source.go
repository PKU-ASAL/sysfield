package observationsource

import (
	"bufio"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// router holds the per-topology writers and the container-id → topology cache.
type router struct {
	base         string
	maxBytes     int64
	maxOpenFiles int
	totalBytes   int64

	mu              sync.Mutex
	ownershipMu     sync.Mutex
	nodes           map[string]ownershipRecord
	cache           map[string]string
	aliases         map[aliasKey]aliasEntry
	negativeAliases map[string]time.Time
	pidFiles        map[pidFileKey]pidFileEntry
	archive         *observationarchive.Writer
	capturing       atomic.Bool
	committed       atomic.Uint64
	lagNanos        atomic.Int64
	lookup          func(string) (string, error)
	lookupFailed    atomic.Bool
	unresolved      atomic.Uint64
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
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	var flushReady <-chan time.Time
	flush := func() error {
		for topology, lines := range batches {
			if e := r.appendBatch(topology, lines); e != nil {
				return e
			}
		}
		batches = map[string][]string{}
		count, size = 0, 0
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		flushReady = nil
		return nil
	}
	for {
		select {
		case <-flushReady:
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
			topology := r.attributeProcess(process)
			if !strings.HasPrefix(topology, "cf-") {
				continue
			}
			line, err := r.annotateNode(line, process, topology)
			if err != nil {
				return err
			}
			if count > 0 && (count >= observationarchive.MaxBatchRecords || size+len(line)+1 > observationarchive.MaxBatchBytes) {
				if e := flush(); e != nil {
					return e
				}
			}
			if count == 0 {
				timer.Reset(100 * time.Millisecond)
				flushReady = timer.C
			}
			batches[topology] = append(batches[topology], line)
			count++
			size += len(line) + 1
			if count >= observationarchive.MaxBatchRecords || size >= observationarchive.MaxBatchBytes {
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
	ExecID      string `json:"exec_id"`
	Docker      string `json:"docker"`
	ContainerID string `json:"container_id"`
	CID         string `json:"cid"`
	PID         int64  `json:"pid"`
	Namespaces  struct {
		PID struct {
			Inum   uint64 `json:"inum"`
			IsHost bool   `json:"is_host"`
		} `json:"pid"`
	} `json:"ns"`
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
	return resolvePIDContainer(pid, namespace, os.ReadFile)
}
func resolvePIDContainer(pid, namespace string, read func(string) ([]byte, error)) string {
	if namespace == "" {
		return ""
	}
	nsPath := filepath.Join(hostProc(), pid, "ns", "pid")
	actual, err := os.Readlink(nsPath)
	if err != nil || actual != "pid:["+namespace+"]" {
		return ""
	}
	data, err := read(filepath.Join(hostProc(), pid, "cgroup"))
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
		lookup = r.resolveDocker
	}
	t, err := lookup(id)
	r.lookupFailed.Store(err != nil)
	if err != nil {
		r.unresolved.Add(1)
	}

	r.mu.Lock()
	if err == nil && (len(id) == 64 || t == "") {
		r.cache[id] = t
	}
	r.mu.Unlock()
	return t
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
	cid := resolvePIDContainer(strconv.FormatInt(p.PID, 10), strconv.FormatUint(p.Namespaces.PID.Inum, 10), func(path string) ([]byte, error) {
		return r.readPIDCgroup(pidFileKey{p.ExecID, p.PID, p.Namespaces.PID.Inum}, path)
	})
	if actual, e := namespaceIdentity(p.PID); e != nil || actual != fmt.Sprintf("pid:[%d]", p.Namespaces.PID.Inum) {
		r.mu.Lock()
		key := pidFileKey{p.ExecID, p.PID, p.Namespaces.PID.Inum}
		if entry, ok := r.pidFiles[key]; ok {
			entry.file.Close()
			delete(r.pidFiles, key)
		}
		r.mu.Unlock()
		return ""
	}
	if cid == "" {
		return ""
	}
	return r.topologyFor(cid)
}
func hostProc() string {
	if p := os.Getenv("SYSFIELD_HOST_PROC"); p != "" {
		return p
	}
	return "/proc"
}
