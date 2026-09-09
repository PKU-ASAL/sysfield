// Command sla-collector turns a scenario's sla.yaml into a Prometheus http_sd
// target list: it resolves each declared service's node name to the node's real
// address (read from sysbox topology, since the IP is derived per-team at apply
// time) and exposes the result for Prometheus to scrape Blackbox Exporter with.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type slaFile struct {
	SLA slaConfig `yaml:"sla"`
}

type slaConfig struct {
	External []externalService `yaml:"external"`
}

type externalService struct {
	Service string `yaml:"service"`
	Node    string `yaml:"node"`
	Probe   probe   `yaml:"probe"`
}

type probe struct {
	Type string `yaml:"type"`
	Port int    `yaml:"port"`
	Path string `yaml:"path"`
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
	sysboxURL := flag.String("sysbox-url", envOr("SYSBOX_URL", "http://127.0.0.1:39876"), "sysbox API base URL")
	slaPath := flag.String("sla", envOr("SLA_CONFIG", ""), "path to sla.yaml")
	listen := flag.String("listen", ":39890", "http_sd listen address")
	flag.Parse()

	if *slaPath == "" {
		log.Fatal("--sla (or SLA_CONFIG) is required")
	}
	cfg, err := loadSLA(*slaPath)
	if err != nil {
		log.Fatalf("load sla.yaml: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/sd", func(w http.ResponseWriter, r *http.Request) {
		targets, err := collect(r.Context(), cfg, *sysboxURL)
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

	log.Printf("sla-collector: serving http_sd on %s (sysbox=%s, sla=%s)", *listen, *sysboxURL, *slaPath)
	srv := &http.Server{Addr: *listen, Handler: mux}
	log.Fatal(srv.ListenAndServe())
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func loadSLA(path string) (slaConfig, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return slaConfig{}, fmt.Errorf("read %s: %w", path, err)
	}
	var f slaFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return slaConfig{}, fmt.Errorf("decode %s: %w", path, err)
	}
	if len(f.SLA.External) == 0 {
		return slaConfig{}, fmt.Errorf("sla.yaml declares no external services")
	}
	return f.SLA, nil
}

// collect resolves every cf- topology's declared services to a target list.
// A service whose node name is absent from a topology is skipped for that
// topology (not every scenario declares the same node set).
func collect(ctx context.Context, cfg slaConfig, sysboxURL string) ([]sdTarget, error) {
	names, err := fetchTopologies(sysboxURL)
	if err != nil {
		return nil, err
	}
	var targets []sdTarget
	for _, topo := range names {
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
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("GET %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
