package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"time"
)

func networkSubnets(docker *http.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		var networks []struct {
			IPAM struct {
				Config []struct{ Subnet string }
			}
		}
		if err := get(ctx, docker, "http://docker/networks", &networks); err != nil || networks == nil {
			http.Error(w, "Docker network inventory unavailable", http.StatusServiceUnavailable)
			return
		}
		subnets := []string{}
		for _, network := range networks {
			for _, config := range network.IPAM.Config {
				if config.Subnet == "" {
					continue
				}
				prefix, err := netip.ParsePrefix(config.Subnet)
				if err != nil {
					http.Error(w, "Docker network inventory contains an invalid subnet", http.StatusServiceUnavailable)
					return
				}
				subnets = append(subnets, prefix.Masked().String())
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(subnets)
	}
}
