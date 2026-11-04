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
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"log"
	"net/http"
	"os"
	"regexp"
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

// sysbox API shapes (only the fields we need).
type topologyList struct {
	Topologies []struct {
		Name string `json:"name"`
	} `json:"topologies"`
}

type topologyStatus struct {
	Name   string `json:"name"`
	Status struct {
		Nodes []struct {
			Name    string `json:"name"`
			Address string `json:"address"`
		} `json:"nodes"`
	} `json:"status"`
}

// sdTarget is one entry of Prometheus' http_sd contract: the Blackbox target
// (host:port) plus the labels the scraped metric should carry.
type sdTarget struct {
	Targets []string          `json:"targets"`
	Labels  map[string]string `json:"labels"`
}

func main() {
	configenv.MustUseCurrent()
	sysboxURL := flag.String("sysbox-url", envOr("SYSBOX_URL", "http://127.0.0.1:39876"), "sysbox API base URL")
	sysfieldURL := flag.String("sysfield-url", envOr("SYSFIELD_URL", "http://127.0.0.1:39880"), "sysfield API base URL")
	listen := flag.String("listen", ":39890", "http_sd listen address")
	flag.Parse()

	// short → 解析后的 sla 声明缓存。sla 是场景发布后不变的（内容寻址），同 short
	// 永远解析到同一份声明，所以缓存永久有效，无需失效。多队打同一题时避免对
	// 同一个 short 每 30s 重复反查 sysfield。
	var slaCache sync.Map

	mux := http.NewServeMux()
	mux.HandleFunc("/sd", func(w http.ResponseWriter, r *http.Request) {
		targets, err := collect(r.Context(), *sysfieldURL, *sysboxURL, &slaCache)
		if err != nil {
			log.Printf("collect targets: %v", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(targets)
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	log.Printf("sla-collector: serving http_sd on %s (sysbox=%s, sysfield=%s)", *listen, *sysboxURL, *sysfieldURL)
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

// collect resolves every cf- topology's declared services to a target list.
// Each topology resolves its own scenario's sla.yaml, so two topologies of
// different scenarios probe different services. A service whose node name is
// absent from a topology is skipped for that topology (not every scenario
// declares the same node set).
func collect(ctx context.Context, sysfieldURL, sysboxURL string, cache *sync.Map) ([]sdTarget, error) {
	names, err := fetchTopologies(sysboxURL)
	if err != nil {
		return nil, err
	}
	var targets []sdTarget
	for _, topo := range names {
		short := topologyShort(topo)
		if short == "" {
			continue
		}
		cfg, ok := loadSLA(sysfieldURL, short, cache)
		if !ok {
			continue
		}
		nodes, err := fetchNodes(sysboxURL, topo)
		if err != nil {
			log.Printf("fetch nodes for %s: %v", topo, err)
			continue
		}
		for _, svc := range cfg.External {
			addr, ok := nodes[svc.Node]
			if !ok {
				continue
			}
			targets = append(targets, sdTarget{
				Targets: []string{fmt.Sprintf("%s:%d", addr, svc.Probe.Port)},
				Labels: map[string]string{
					"service":  svc.Service,
					"topology": topo,
					"node":     svc.Node,
				},
			})
		}
	}
	return targets, nil
}

// fetchTopologies returns the names of every cf- prefixed topology.
func fetchTopologies(sysboxURL string) ([]string, error) {
	var list topologyList
	if err := getJSON(sysboxURL+"/v1/topologies", &list); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list.Topologies))
	for _, t := range list.Topologies {
		if strings.HasPrefix(t.Name, "cf-") {
			names = append(names, t.Name)
		}
	}
	return names, nil
}

// fetchNodes returns node name → address for one topology.
func fetchNodes(sysboxURL, topology string) (map[string]string, error) {
	var st topologyStatus
	if err := getJSON(sysboxURL+"/v1/topologies/"+topology, &st); err != nil {
		return nil, err
	}
	nodes := make(map[string]string, len(st.Status.Nodes))
	for _, n := range st.Status.Nodes {
		if n.Address != "" {
			nodes[n.Name] = n.Address
		}
	}
	return nodes, nil
}

func getJSON(url string, out any) error {
	// This helper is used only for Sysbox inventory, never sysfield requests.
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build Sysbox request: %w", err)
	}
	if token := os.Getenv("SYSBOX_API_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
