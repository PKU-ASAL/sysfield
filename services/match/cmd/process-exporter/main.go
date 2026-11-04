// Command process-exporter derives a process-liveness metric from Tetragon's
// process_exec/process_exit events: for every key process a scenario declares
// in its sla.yaml internal block, it reports 1 while the process has been seen
// to start and not yet exit, 0 after it exits. It is the "进程存活" half of SLA
// observation — the internal, node-side complement to Blackbox reachability
// (external, contestant-side), which the sla-collector serves.
//
// It consumes committed Tetragon JSONL segments written by sysfield-observation-consumer,
// resolving each archive topology's scenario through the control plane. It
// persists liveness with the consumer cursor in one atomic snapshot. Matching
// uses the
// scenario's declared key processes. Matching is on binary (basename — a JVM
// path is image-specific, but "java" is stable) plus an optional command-line
// substring (the discriminator for script services and for the right java among
// several, e.g. "jetty" vs "mvn").
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"log"
	"net/http"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	ProcessExec       *procEvent `json:"process_exec"`
	ProcessExit       *procEvent `json:"process_exit"`
	ProcessKprobe     *procEvent `json:"process_kprobe"`
	ProcessTracepoint *procEvent `json:"process_tracepoint"`
}

type procEvent struct {
	Process procInfo `json:"process"`
}

type procInfo struct {
	ExecID    string `json:"exec_id"`
	Node      string `json:"sysfield_node"`
	Binary    string `json:"binary"`
	Arguments string `json:"arguments"`
	Docker    string `json:"docker"`
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
}

// UnmarshalJSON reads archived legacy records without rewriting their evidence bytes.
func (p *procInfo) UnmarshalJSON(raw []byte) error {
	type plain procInfo
	var record struct {
		plain
		LegacyNode string `json:"cyberfield_node"`
	}
	if err := json.Unmarshal(raw, &record); err != nil {
		return err
	}
	if record.Node != "" && record.LegacyNode != "" && record.Node != record.LegacyNode {
		return fmt.Errorf("conflicting observation node identities")
	}
	*p = procInfo(record.plain)
	if p.Node == "" {
		p.Node = record.LegacyNode
	}
	return nil
}

// ── container id → topology (same discipline as sysfield-observation-consumer) ──────────────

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
func slaForTopology(sysfieldURL, topology string, cache *sync.Map) slaConfig {
	short := topologyShort(topology)
	if short == "" {
		return slaConfig{}
	}
	if v, ok := cache.Load(short); ok {
		return v.(slaConfig)
	}
	cfg, ok := fetchConfiguration(sysfieldURL, short)
	if ok {
		cache.Store(short, cfg)
	}
	return cfg
}

func fetchAndParse(sysfieldURL, short string) slaConfig {
	cfg, _ := fetchConfiguration(sysfieldURL, short)
	return cfg
}
func fetchConfiguration(sysfieldURL, short string) (slaConfig, bool) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", sysfieldURL+"/v1/scenarios?short="+short, nil)
	if err != nil {
		return slaConfig{}, false
	}
	token, tokenErr := serviceidentity.Read(os.Getenv("SYSFIELD_INTERNAL_TOKEN_FILE"))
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
// exec_id: exec/kernel subject activity records it; exit terminates it. A service
// is alive while at least one of its recorded exec_ids is still present.
// Tracking exec_id (not a per-service boolean) is what keeps a
// "master + worker/backend" daemon from flapping dead when a worker exits while
// the master lives (postgres's 900 backend exits must not outvote the one
// postmaster that is still up).
type processIdentity struct{ topology, execID string }
type processPID struct {
	topology string
	pid      int
}
type processImage struct {
	execID  string
	started time.Time
}

type liveness struct {
	mu        sync.Mutex
	alive     map[processIdentity][]procKey // exec_id → procKey, currently-live matched processes
	meta      map[procKey]internalService
	exited    map[processIdentity]bool
	images    map[processPID]processImage
	maxExited int
}

func newLiveness() *liveness {
	return &liveness{alive: map[processIdentity][]procKey{}, meta: map[procKey]internalService{}, exited: map[processIdentity]bool{}, images: map[processPID]processImage{}, maxExited: 100000}
}

// observe records one event against a topology's internal declarations. isExec
// marks a start (record the exec_id) or an exit (remove it); events matching no
// declaration are ignored.
// Positive evidence can be exec or a native kprobe/tracepoint SUBJECT. This
// adopts daemonized/forked children that never performed a second execve.
// Terminal exec IDs prevent delayed activity from resurrecting an exited task.
func (l *liveness) observe(topology string, cfg slaConfig, isLive bool, info procInfo) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, svc := range cfg.Internal {
		l.meta[procKey{topology, svc.Service}] = svc
	}
	if info.ExecID == "" {
		return nil
	}
	identity := processIdentity{topology, info.ExecID}
	if l.exited[identity] && isLive {
		return nil
	}
	// execve replaces a process image without emitting EXIT for the old exec_id.
	// A forked JVM/Go child may expose inherited service activity immediately
	// before execing an unrelated helper. Keep a durable image floor per SLA PID.
	pid := processPID{topology, info.PID}
	previous, tracked := l.images[pid]
	candidate := tracked
	for _, svc := range cfg.Internal {
		if (svc.Node == "" || svc.Node == info.Node) && match(info, svc.Process) {
			candidate = true
		}
	}
	if candidate && info.PID > 0 && info.StartTime != "" {
		started, err := time.Parse(time.RFC3339Nano, info.StartTime)
		if err != nil {
			return fmt.Errorf("invalid process image timestamp")
		}
		if tracked && previous.execID != info.ExecID {
			if !started.After(previous.started) {
				return nil
			}
			old := processIdentity{topology, previous.execID}
			if !l.exited[old] && len(l.exited) >= l.maxExited {
				return fmt.Errorf("process lifecycle tombstone capacity exceeded; cursor retained")
			}
			l.exited[old] = true
			delete(l.alive, old)
		}
		if !tracked && len(l.images) >= l.maxExited {
			return fmt.Errorf("process image capacity exceeded; cursor retained")
		}
		l.images[pid] = processImage{info.ExecID, started}
	}
	if !isLive {
		candidate := tracked || len(l.alive[identity]) > 0
		for _, svc := range cfg.Internal {
			if match(info, process{Binary: svc.Process.Binary}) {
				candidate = true
			}
		}
		if candidate && !l.exited[identity] {
			if len(l.exited) >= l.maxExited {
				return fmt.Errorf("process lifecycle tombstone capacity exceeded; cursor retained")
			}
			l.exited[identity] = true
		}
		delete(l.alive, identity)
		return nil
	}
	if l.exited[identity] {
		return nil
	}
	keys := []procKey{}
	for _, svc := range cfg.Internal {
		if (svc.Node != "" && svc.Node != info.Node) || !match(info, svc.Process) {
			continue
		}
		keys = append(keys, procKey{topology, svc.Service})
	}
	if len(keys) > 0 {
		l.alive[identity] = keys
	}
	return nil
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
	for _, keys := range l.alive {
		for _, key := range keys {
			aliveSet[key] = true
		}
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
	configenv.MustUseCurrent()
	sysfieldURL := flag.String("sysfield-url", envOr("SYSFIELD_URL", "http://127.0.0.1:39880"), "sysfield API base URL")
	listen := flag.String("listen", ":39891", "metrics listen address")
	archive := flag.String("observations-dir", envOr("SYSFIELD_OBS_DIR", "/data/campaigns"), "committed observation archive root")
	state := flag.String("state", envOr("SYSFIELD_PROCESS_STATE", "/var/lib/process-exporter/state.json"), "atomic liveness and cursor snapshot")
	flag.Parse()
	live := newLiveness()
	var cache sync.Map
	c, err := newArchiveConsumer(*archive, *state, live, func(topology string) (slaConfig, error) {
		short := topologyShort(topology)
		if short == "" {
			return slaConfig{}, fmt.Errorf("invalid topology scenario identity")
		}
		if v, ok := cache.Load(short); ok {
			return v.(slaConfig), nil
		}
		cfg, ok := fetchConfiguration(*sysfieldURL, short)
		if !ok {
			return slaConfig{}, fmt.Errorf("scenario configuration unavailable")
		}
		cache.Store(short, cfg)
		return cfg, nil
	})
	if err != nil {
		log.Fatal(err)
	}
	var healthy atomic.Bool
	go func() {
		for {
			err := c.pass()
			healthy.Store(err == nil)
			if err != nil {
				log.Printf("process-exporter archive unavailable: %v", err)
			}
			time.Sleep(time.Second)
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "archive consumer unavailable", 503)
			return
		}
		live.metrics(w, r)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if !healthy.Load() {
			http.Error(w, "archive consumer unavailable", 503)
			return
		}
		w.WriteHeader(200)
	})
	log.Fatal(http.ListenAndServe(*listen, mux))
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
