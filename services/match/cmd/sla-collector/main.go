// Command sla-collector turns each scenario's sla.yaml into a Prometheus
// http_sd target list. A topology name embeds the short hash of its scenario
// revision id, so the collector resolves every cf- topology back to its
// scenario (via sysfield's GET /v1/scenarios?short=), parses that scenario's
// sla.yaml, and resolves each declared service's node name to the node's real
// address (read from sysbox topology, since the IP is derived per-team at apply
// time). The result is the target list Prometheus scrapes Blackbox Exporter
// with.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/serviceidentity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

type slaFile struct {
	SLA slaConfig `yaml:"sla"`
}

// slaConfig is one scenario's service-availability declaration. External lists
// what the SLA collector probes from outside (Blackbox reachability); Internal
// lists the key processes whose liveness the process exporter derives from
// Tetragon process events — it is parsed here so the two share one schema, even
// though this command only consumes External.
type slaConfig struct {
	External []externalService `yaml:"external"`
	Internal []internalService `yaml:"internal"`
}

type externalService struct {
	Service string `yaml:"service"`
	Node    string `yaml:"node"`
	Probe   probe  `yaml:"probe"`
}

type probe struct {
	Type string `yaml:"type"`
	Port int    `yaml:"port"`
	Path string `yaml:"path"`
}

type internalService struct {
	Service string  `yaml:"service"`
	Node    string  `yaml:"node"`
	Process process `yaml:"process"`
}

// process identifies a key process by its binary and an optional command-line
// substring. binary alone distinguishes a compiled daemon (java, redis-server,
// mysqld); args disambiguates a script run under a shared interpreter
// (python3 main.py, node server.js) and pins down the right java when a JVM
// launcher forks the real server.
type process struct {
	Binary string `yaml:"binary"`
	Args   string `yaml:"args"`
}

// sdTarget is one entry of Prometheus' http_sd contract: the Blackbox target
// (host:port) plus the labels the scraped metric should carry.
type sdTarget struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

func main() {
	configenv.MustUseCurrent()
	sysfieldURL := flag.String("sysfield-url", envOr("SYSFIELD_URL", "http://127.0.0.1:39880"), "sysfield API base URL")
	listen := flag.String("listen", ":39890", "http_sd listen address")
	flag.Parse()

	// short → 解析后的 sla 声明缓存。sla 是场景发布后不变的（内容寻址），同 short
	// 永远解析到同一份声明，所以缓存永久有效，无需失效。多队打同一题时避免对
	// 同一个 short 每 30s 重复反查 sysfield。
	var slaCache sync.Map
	state := &workerErrors{}

	mux := http.NewServeMux()
	mux.HandleFunc("/sd", func(w http.ResponseWriter, r *http.Request) {
		workers, err := fetchTargets(r.Context(), *sysfieldURL)
		if err != nil {
			log.Printf("collect targets: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		state.record(workers)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(collect(workers, func(short string) (slaConfig, bool) { return loadSLA(*sysfieldURL, short, &slaCache) }))
	})
	// /metrics tells Prometheus which workers could not be asked, so a missing target is not mistaken for a
	// healthy worker with nothing to probe.
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(state.render()))
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	log.Printf("sla-collector: serving http_sd on %s (sysfield=%s)", *listen, *sysfieldURL)
	srv := &http.Server{Addr: *listen, Handler: mux}
	log.Fatal(srv.ListenAndServe())
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// topologyShort extracts the 8-hex scenario-revision short from a topology name
// (cf-<campaign>-<team>-<short>-g<generation>). The short is the last 8-hex
// segment before the trailing -g<generation>, which the anchor pins down.
var shortRe = regexp.MustCompile(`-([0-9a-f]{8})-g\d+$`)

func topologyShort(name string) string {
	m := shortRe.FindStringSubmatch(name)
	if m == nil {
		return ""
	}
	return m[1]
}

func parseSLA(raw []byte) (slaConfig, error) {
	var f slaFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return slaConfig{}, fmt.Errorf("decode sla.yaml: %w", err)
	}
	return f.SLA, nil
}

// fetchSLA resolves a topology's scenario short back to its sla.yaml text via
// sysfield. An empty string (with no error) means the short matched no
// scenario or the scenario published no sla.yaml — the caller skips it.
func fetchSLA(sysfieldURL, short string) (string, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequest("GET", sysfieldURL+"/v1/scenarios?short="+short, nil)
	if err != nil {
		return "", err
	}
	token, tokenErr := serviceidentity.Read(os.Getenv("SYSFIELD_INTERNAL_TOKEN_FILE"))
	if tokenErr != nil {
		return "", fmt.Errorf("read service identity: %w", tokenErr)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET scenarios?short=%s: %w", short, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("GET scenarios?short=%s: status %d", short, resp.StatusCode)
	}
	var res struct {
		SLA string `json:"sla"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return "", fmt.Errorf("decode scenarios?short=%s: %w", short, err)
	}
	return res.SLA, nil
}

// loadSLA returns a topology's scenario sla declaration, cached by short. The
// mapping is scenario-wide and static once published — the same short always
// resolves to the same sla — so a hit never goes stale. A fetch or parse
// failure is not cached: a transient error is retried on the next round.
func loadSLA(sysfieldURL, short string, cache *sync.Map) (slaConfig, bool) {
	if v, ok := cache.Load(short); ok {
		return v.(slaConfig), true
	}
	sla, err := fetchSLA(sysfieldURL, short)
	if err != nil {
		log.Printf("fetch sla for short %s: %v", short, err)
		return slaConfig{}, false
	}
	cfg, err := parseSLA([]byte(sla))
	if err != nil {
		log.Printf("parse sla for short %s: %v", short, err)
		return slaConfig{}, false
	}
	cache.Store(short, cfg)
	return cfg, true
}

// collect resolves every worker's cf- topologies' declared services to a target list. Each topology resolves its
// own scenario's sla.yaml, so two topologies of different scenarios probe different services. A service whose node
// name is absent from a topology is skipped for that topology (not every scenario declares the same node set).
// Every target carries the worker that holds the environment. A worker that could not be asked contributes
// whatever it did answer and nothing more; it never makes another worker's targets disappear.
func collect(workers []slatargets.Worker, load func(short string) (slaConfig, bool)) []sdTarget {
	targets := []sdTarget{}
	for _, worker := range workers {
		if worker.Unprobed {
			// Registered but with no probe of its own: the control plane cannot reach this worker's environment
			// network, so there is nothing honest to probe (see sla_collector_worker_unprobed).
			continue
		}
		for _, topo := range worker.Topologies {
			short := topologyShort(topo.Name)
			if short == "" {
				continue
			}
			cfg, ok := load(short)
			if !ok {
				continue
			}
			for _, svc := range cfg.External {
				addr, ok := topo.Nodes[svc.Node]
				if !ok {
					continue
				}
				labels := map[string]string{
					"service":  svc.Service,
					"topology": topo.Name,
					"node":     svc.Node,
					"worker":   worker.Worker,
				}
				if worker.ProbeHost != "" {
					// Prometheus rewrites the scrape address to this worker's own Blackbox (prometheus.yml).
					labels["__meta_sysfield_probe_host"] = worker.ProbeHost
				}
				targets = append(targets, sdTarget{Targets: []string{fmt.Sprintf("%s:%d", addr, svc.Probe.Port)}, Labels: labels})
			}
		}
	}
	return targets
}

// workerErrors remembers, from the last round, which workers the control plane could not fully ask.
type workerErrors struct {
	mu       sync.Mutex
	workers  map[string]bool
	unprobed map[string]bool
}

func (e *workerErrors) record(workers []slatargets.Worker) {
	next, unprobed := make(map[string]bool, len(workers)), make(map[string]bool, len(workers))
	for _, w := range workers {
		next[w.Worker] = w.Error != ""
		unprobed[w.Worker] = w.Unprobed
	}
	e.mu.Lock()
	e.workers, e.unprobed = next, unprobed
	e.mu.Unlock()
}

func (e *workerErrors) render() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	names := make([]string, 0, len(e.workers))
	for name := range e.workers {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# HELP sla_collector_worker_error 1 when the worker's environments could not be listed completely in the last round.\n")
	b.WriteString("# TYPE sla_collector_worker_error gauge\n")
	for _, name := range names {
		v := 0
		if e.workers[name] {
			v = 1
		}
		fmt.Fprintf(&b, "sla_collector_worker_error{worker=%q} %d\n", name, v)
	}
	b.WriteString("# HELP sla_collector_worker_unprobed 1 when the worker is registered without a service probe of its own, so its environments are not probed at all.\n")
	b.WriteString("# TYPE sla_collector_worker_unprobed gauge\n")
	for _, name := range names {
		v := 0
		if e.unprobed[name] {
			v = 1
		}
		fmt.Fprintf(&b, "sla_collector_worker_unprobed{worker=%q} %d\n", name, v)
	}
	return b.String()
}

// fetchTargets asks the control plane where every worker's environments answer. The collector holds no runtime
// credential: it uses the same service identity it already uses to read scenarios.
func fetchTargets(ctx context.Context, sysfieldURL string) ([]slatargets.Worker, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sysfieldURL+"/v1/sla-targets", nil)
	if err != nil {
		return nil, err
	}
	token, err := serviceidentity.Read(os.Getenv("SYSFIELD_INTERNAL_TOKEN_FILE"))
	if err != nil {
		return nil, fmt.Errorf("read service identity: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("GET sla-targets: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("GET sla-targets: status %d", resp.StatusCode)
	}
	var body struct {
		Workers []slatargets.Worker `json:"workers"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode sla-targets: %w", err)
	}
	return body.Workers, nil
}
