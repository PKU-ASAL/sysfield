// Command process-exporter derives a process-liveness metric from Tetragon's
// process_exec/process_exit events: for every key process a scenario declares
// in its sla.yaml internal block, it reports 1 while the process has been seen
// to start and not yet exit, 0 after it exits. It is the "进程存活" half of SLA
// observation — the internal, node-side complement to Blackbox reachability
// (external, contestant-side), which the sla-collector serves.
//
// It consumes the same Tetragon event stream as cyberfield-obs
// (`tetra getevents -o json`), but is competition-aware where obs is
// competition-blind: it resolves a topology's short back to its scenario via
// cyberfield's GET /v1/scenarios?short= and matches events against that
// scenario's declared key processes. Matching is on binary (basename — a JVM
// path is image-specific, but "java" is stable) plus an optional command-line
// substring (the discriminator for script services and for the right java among
// several, e.g. "jetty" vs "mvn").
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/serviceidentity"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// ── sla.yaml schema (internal half) ──────────────────────────────────────────
// Mirrors cmd/sla-collector's schema; this command consumes only Internal.

type slaFile struct {
	SLA slaConfig `yaml:"sla"`
}

type slaConfig struct {
	Internal []internalService `yaml:"internal"`
}

type internalService struct {
	Service string  `yaml:"service"`
	Node    string  `yaml:"node"`
	Process process `yaml:"process"`
}

// process identifies a key process by binary and an optional command-line
// substring. binary matches the basename of the executable (a JVM's full path
// is image-specific; "java" is not). args discriminates scripts under a shared
// interpreter (python3 main.py, node server.js) and pins down the right java
// when a launcher forks the real server (jetty vs mvn).
type process struct {
	Binary string `yaml:"binary"`
	Args   string `yaml:"args"`
}

// ── Tetragon event shape (only what we read) ─────────────────────────────────

// event is one Tetragon line; process_exec and process_exit are mutually
// exclusive top-level keys. Both carry a process object with the same fields.
type event struct {
	ProcessExec *procEvent `json:"process_exec"`
	ProcessExit *procEvent `json:"process_exit"`
}

type procEvent struct {
	Process procInfo `json:"process"`
}

type procInfo struct {
	ExecID    string `json:"exec_id"`
	Binary    string `json:"binary"`
	Arguments string `json:"arguments"`
	Docker    string `json:"docker"`
	PID       int    `json:"pid"`
}

// ── container id → topology (same discipline as cyberfield-obs) ──────────────

// resolver maps a Tetragon event line to its sysbox.topology label, caching the
// docker-inspect result per container id. The pid → cgroup → outer docker id
// path is the reliable one for sysbox containers, whose process.docker field is
// the *inner* system container id rather than the outer id carrying the label.
type resolver struct {
	mu    sync.Mutex
	cache map[string]string
}

func newResolver() *resolver {
	return &resolver{cache: map[string]string{}}
}

// topologyForLine resolves an event line's topology: docker field first, then
// the pid → cgroup fallback for sysbox containers.
func (r *resolver) topologyForLine(line string) string {
	if id := containerID(line); id != "" {
		if t := r.topologyFor(id); t != "" {
			return t
		}
	}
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

func (r *resolver) topologyFor(id string) string {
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
	// index access for a dotted label key (sysbox.topology): Go templates would
	// parse .sysbox.topology as nested fields otherwise.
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

// containerID extracts the container id from an event by searching for the
// first string that looks like a docker id (12+ hex chars), whichever field
// name the Tetragon version uses.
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

// pidToContainerID reverse-looks-up a host pid's outer docker id from its
// cgroup path (/system.slice/docker-<id>.scope).
func pidToContainerID(pid string) string {
	data, err := os.ReadFile("/proc/" + pid + "/cgroup")
	if err != nil {
		return ""
	}
	m := cgroupRe.FindStringSubmatch(string(data))
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

var cgroupRe = regexp.MustCompile(`docker-([0-9a-f]{12,64})\.scope`)

// ── topology short → sla (same discipline as sla-collector) ──────────────────

var shortRe = regexp.MustCompile(`-([0-9a-f]{8})-g\d+$`)

func topologyShort(name string) string {
	m := shortRe.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1]
}

// slaForTopology returns a topology's scenario internal declarations, cached by
// short (the mapping is scenario-wide, shared by every team's topology of that
// scenario). An empty internal list is not an error — the scenario just
// declares no key processes.
func slaForTopology(cyberfieldURL, topology string, cache *sync.Map) slaConfig {
	short := topologyShort(topology)
	if short == "" {
		return slaConfig{}
	}
	if v, ok := cache.Load(short); ok {
		return v.(slaConfig)
	}
	cfg, ok := fetchConfiguration(cyberfieldURL, short)
	if ok {
		cache.Store(short, cfg)
	}
	return cfg
}

func fetchAndParse(cyberfieldURL, short string) slaConfig {
	cfg, _ := fetchConfiguration(cyberfieldURL, short)
	return cfg
}
func fetchConfiguration(cyberfieldURL, short string) (slaConfig, bool) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", cyberfieldURL+"/v1/scenarios?short="+short, nil)
	if err != nil {
		return slaConfig{}, false
	}
	token, tokenErr := serviceidentity.Read(os.Getenv("CYBERFIELD_INTERNAL_TOKEN_FILE"))
	if tokenErr != nil {
		log.Printf("service identity unavailable: %v", tokenErr)
		return slaConfig{}, false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("fetch sla for short %s: %v", short, err)
		return slaConfig{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		log.Printf("fetch sla for short %s: status %d", short, resp.StatusCode)
		return slaConfig{}, false
	}
	var res struct {
		SLA string `json:"sla"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		log.Printf("decode sla for short %s: %v", short, err)
		return slaConfig{}, false
	}
	if res.SLA == "" {
		return slaConfig{}, true
	}
	var f slaFile
	if err := yaml.Unmarshal([]byte(res.SLA), &f); err != nil {
		log.Printf("parse sla for short %s: %v", short, err)
		return slaConfig{}, false
	}
	return f.SLA, true
}

// ── process-liveness state ───────────────────────────────────────────────────

// procKey identifies one (topology, service) liveness series.
type procKey struct {
	topology string
	service  string
}

// liveness tracks the currently-live matched processes by their Tetragon
// exec_id: process_exec records the exec_id, process_exit removes it. A service
// is alive while at least one of its recorded exec_ids is still present.
// Tracking exec_id (not a per-service boolean) is what keeps a
// "master + worker/backend" daemon from flapping dead when a worker exits while
// the master lives (postgres's 900 backend exits must not outvote the one
// postmaster that is still up).
type liveness struct {
	mu    sync.Mutex
	alive map[string]procKey // exec_id → procKey, currently-live matched processes
	meta  map[procKey]internalService
}

func newLiveness() *liveness {
	return &liveness{alive: map[string]procKey{}, meta: map[procKey]internalService{}}
}

// observe records one event against a topology's internal declarations. isExec
// marks a start (record the exec_id) or an exit (remove it); events matching no
// declaration are ignored.
func (l *liveness) observe(topology string, cfg slaConfig, isExec bool, info procInfo) {
	for _, svc := range cfg.Internal {
		if !match(info, svc.Process) {
			continue
		}
		key := procKey{topology: topology, service: svc.Service}
		l.mu.Lock()
		l.meta[key] = svc
		if isExec {
			l.alive[info.ExecID] = key
		} else {
			delete(l.alive, info.ExecID)
		}
		l.mu.Unlock()
	}
}

func match(info procInfo, p process) bool {
	if p.Binary == "" {
		return false
	}
	if info.Binary != p.Binary && path.Base(info.Binary) != p.Binary {
		return false
	}
	if p.Args != "" && !strings.Contains(info.Arguments, p.Args) {
		return false
	}
	return true
}

// metrics renders the Prometheus text exposition of the current state.
func (l *liveness) metrics(w http.ResponseWriter, _ *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()

	// Project which declared services have at least one live process.
	aliveSet := make(map[procKey]bool, len(l.alive))
	for _, key := range l.alive {
		aliveSet[key] = true
	}

	keys := make([]procKey, 0, len(l.meta))
	for k := range l.meta {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].topology != keys[j].topology {
			return keys[i].topology < keys[j].topology
		}
		return keys[i].service < keys[j].service
	})

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintln(w, "# HELP process_alive 关键进程存活：1=至少一个匹配进程已启动且未退出，0=已全部退出")
	fmt.Fprintln(w, "# TYPE process_alive gauge")
	for _, k := range keys {
		meta := l.meta[k]
		v := 0
		if aliveSet[k] {
			v = 1
		}
		fmt.Fprintf(w, "process_alive{topology=%q,node=%q,service=%q} %d\n", k.topology, meta.Node, k.service, v)
	}
}

// ── main ─────────────────────────────────────────────────────────────────────

func main() {
	cyberfieldURL := flag.String("cyberfield-url", envOr("CYBERFIELD_URL", "http://127.0.0.1:39880"), "cyberfield API base URL")
	listen := flag.String("listen", ":39891", "metrics listen address")
	flag.Parse()

	resolver := newResolver()
	live := newLiveness()
	var slaCache sync.Map

	go func() {
		consume(os.Stdin, resolver, live, &slaCache, *cyberfieldURL)
		// The stream is owned by the upstream tetra process. Keeping the HTTP
		// server alive after EOF would permanently expose stale metrics. Let
		// the existing container supervisor restart the whole pipeline.
		log.Fatal("process-exporter: event stream ended; restarting for reconnection")
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", live.metrics)
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	log.Printf("process-exporter: serving metrics on %s (cyberfield=%s)", *listen, *cyberfieldURL)
	log.Fatal(http.ListenAndServe(*listen, mux))
}

func consume(in io.Reader, resolver *resolver, live *liveness, slaCache *sync.Map, cyberfieldURL string) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 1024*1024), 64*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}

		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			continue
		}
		var info procInfo
		var isExec bool
		switch {
		case e.ProcessExec != nil:
			info, isExec = e.ProcessExec.Process, true
		case e.ProcessExit != nil:
			info, isExec = e.ProcessExit.Process, false
		default:
			continue
		}
		if info.Binary == "" {
			continue
		}

		topology := resolver.topologyForLine(line)
		if topology == "" || !strings.HasPrefix(topology, "cf-") {
			continue
		}

		cfg := slaForTopology(cyberfieldURL, topology, slaCache)
		live.observe(topology, cfg, isExec, info)
	}
	if err := scanner.Err(); err != nil {
		log.Printf("process-exporter: read stdin: %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
