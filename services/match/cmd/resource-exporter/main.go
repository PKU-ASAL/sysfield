// resource-exporter samples local Docker resources identified by Sysbox inventory.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/sysbox"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/resourceusage"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

var containerID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type stats struct {
	CPU struct {
		Usage struct {
			Total uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
	} `json:"cpu_stats"`
	Memory struct {
		Usage, Limit uint64
		Stats        map[string]uint64
	} `json:"memory_stats"`
	Networks map[string]struct {
		RX uint64 `json:"rx_bytes"`
		TX uint64 `json:"tx_bytes"`
	} `json:"networks"`
}

func workingSet(s stats) uint64 {
	cache := s.Memory.Stats["inactive_file"]
	if cache == 0 {
		cache = s.Memory.Stats["total_inactive_file"]
	}
	if cache > s.Memory.Usage {
		return s.Memory.Usage
	}
	return s.Memory.Usage - cache
}
func env(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}
func main() {
	configenv.MustUseCurrent()
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("SYSFIELD_DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()
	inventory, err := sysbox.NewClientWithToken(env("SYSBOX_URL", "http://sysbox-api:9876"), os.Getenv("SYSBOX_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}
	docker := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", env("DOCKER_SOCKET", "/var/run/docker.sock"))
	}}}
	// Docker engine ID identifies the actual runtime host, never the API host.
	var info struct{ ID string }
	if err = get(ctx, docker, "http://docker/info", &info); err != nil || info.ID == "" {
		log.Fatalf("Docker host identity unavailable: %v", err)
	}
	store := postgres.NewAssignmentRepository(pool)
	expectation, err := observationConfig(env("SYSFIELD_OBSERVATION_EXPECTED", "false"))
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /network-subnets", networkSubnets(docker))
	mux.Handle("GET /observation-config", expectation)
	mux.Handle("GET /runtime-metrics", runtimeMetrics(store))
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		records, err := store.LoadActive(ctx)
		if err != nil {
			http.Error(w, "inventory unavailable", 503)
			return
		}
		var out strings.Builder
		errors := 0
		for _, record := range records {
			if !record.Assignment.Active || record.CampaignState != "open" {
				continue
			}
			owners, err := resourceusage.Discover(ctx, inventory, info.ID, record.Assignment)
			if err != nil {
				errors++
				continue
			}
			for _, owner := range owners {
				if owner.Resource.Provider != "docker" || !containerID.MatchString(owner.Resource.ExternalID) {
					continue
				}
				labels := fmt.Sprintf("host_id=%q,campaign_id=%q,team_id=%q,assignment_id=%q,generation=%q,topology=%q,node=%q,container_id=%q", info.ID, owner.CampaignID, owner.TeamID, owner.AssignmentID, fmt.Sprint(owner.Generation), owner.Topology, owner.Resource.Name, owner.Resource.ExternalID)
				var s stats
				err = get(ctx, docker, "http://docker/containers/"+url.PathEscape(owner.Resource.ExternalID)+"/stats?stream=false&one-shot=true", &s)
				if err != nil {
					errors++
					fmt.Fprintf(&out, "sysfield_resource_sample_success{%s} 0\n", labels)
					continue
				}
				fmt.Fprintf(&out, "sysfield_resource_sample_success{%s} 1\n", labels)
				fmt.Fprintf(&out, "sysfield_resource_cpu_seconds_total{%s} %g\n", labels, float64(s.CPU.Usage.Total)/1e9)
				fmt.Fprintf(&out, "sysfield_resource_memory_bytes{%s} %d\n", labels, workingSet(s))
				fmt.Fprintf(&out, "sysfield_resource_memory_limit_bytes{%s} %d\n", labels, s.Memory.Limit)
				var rx, tx uint64
				for _, n := range s.Networks {
					rx += n.RX
					tx += n.TX
				}
				fmt.Fprintf(&out, "sysfield_resource_network_receive_bytes_total{%s} %d\nsysfield_resource_network_transmit_bytes_total{%s} %d\n", labels, rx, labels, tx)
			}
		}
		fmt.Fprintf(&out, "sysfield_resource_scrape_errors %d\n", errors)
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		io.WriteString(w, out.String())
	})
	log.Fatal((&http.Server{Addr: env("LISTEN_ADDR", ":39892"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}).ListenAndServe())
}
func get(ctx context.Context, c *http.Client, address string, target any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(target)
}
