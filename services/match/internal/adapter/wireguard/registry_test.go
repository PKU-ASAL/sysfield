package wireguard

import (
	"encoding/json"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestRegistryPinsLeaseDestinationAndRetainsScopedAdapter(t *testing.T) {
	configs := map[string]GatewayConfig{"worker-02": {ID: "gw-02", URL: "http://worker-02:49881", ControlToken: strings.Repeat("x", 32), Scoped: true}}
	raw, err := json.Marshal(configs)
	require.NoError(t, err)
	registry, err := NewRegistry(string(raw), nil)
	require.NoError(t, err)
	gateway, err := registry.ForWorker("worker-02")
	require.NoError(t, err)
	_, ok := gateway.Dataplane.(appaccess.ScopedDataplane)
	require.True(t, ok)
	_, err = registry.ForWorker("unmapped")
	require.Error(t, err)
	_, err = registry.ForLease("gw-02", "http://untrusted:49881")
	require.Error(t, err)
	_, err = registry.ForLease("old-gw", "http://worker-02:49881")
	require.Error(t, err)
	_, err = registry.ForLease("gw-02", "http://worker-02:49881/")
	require.NoError(t, err)
	plain := configs["worker-02"]
	plain.Scoped = false
	configs["worker-02"] = plain
	raw, err = json.Marshal(configs)
	require.NoError(t, err)
	registry, err = NewRegistry(string(raw), nil)
	require.NoError(t, err)
	gateway, err = registry.WithRequiredScope().ForLease("gw-02", "http://worker-02:49881")
	require.NoError(t, err)
	_, ok = gateway.Dataplane.(appaccess.ScopedDataplane)
	require.True(t, ok)
}

func TestRegistryRejectsInvalidAndAmbiguousConfiguration(t *testing.T) {
	for _, variant := range []string{"empty", "token", "userinfo", "query", "fragment", "duplicate id", "duplicate worker"} {
		t.Run(variant, func(t *testing.T) {
			cfg := GatewayConfig{ID: "gw", URL: "http://worker:49881", ControlToken: strings.Repeat("x", 32)}
			switch variant {
			case "token":
				cfg.ControlToken = ""
			case "userinfo":
				cfg.URL = "http://user@worker:49881"
			case "query":
				cfg.URL += "?token=fixture"
			case "fragment":
				cfg.URL += "#fragment"
			}
			configs := map[string]GatewayConfig{"worker": cfg}
			if variant == "empty" {
				configs = map[string]GatewayConfig{}
			}
			if variant == "duplicate id" {
				configs["other"] = cfg
			}
			if variant == "duplicate worker" {
				other := cfg
				other.ID = "other"
				configs[" worker "] = other
			}
			raw, err := json.Marshal(configs)
			require.NoError(t, err)
			_, err = NewRegistry(string(raw), nil)
			require.Error(t, err)
		})
	}
}

func TestAnEmptyRegistryHasNoGatewayUntilReplacedWithOne(t *testing.T) {
	r := EmptyRegistry(nil)
	_, err := r.ForWorker("worker-a")
	require.Error(t, err)
	_, err = r.ForLease("gateway-a", "http://10.0.0.2:39881")
	require.Error(t, err)
	require.Error(t, r.Replace(`{}`), "an empty map is still refused as a replacement")
}
