package wireguard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
)

type GatewayConfig struct {
	ID           string `json:"id"`
	URL          string `json:"url"`
	ControlToken string `json:"control_token,omitempty"`
	Scoped       bool   `json:"scoped,omitempty"`
}

// Registry is the explicit Agent-to-gateway map. It deliberately has no
// default entry: an unmapped Agent fails closed.
type Registry struct {
	byAgent      map[string]GatewayConfig
	byID         map[string]GatewayConfig
	http         *http.Client
	requireScope bool
}

// WithRequiredScope is startup configuration. The VM deployment requires every
// gateway to enforce destination scope, including restored legacy leases.
func (r *Registry) WithRequiredScope() *Registry {
	r.requireScope = true
	return r
}

func NewRegistry(raw string, httpClient *http.Client) (*Registry, error) {
	var configs map[string]GatewayConfig
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON is required")
	}
	if err := json.Unmarshal([]byte(raw), &configs); err != nil {
		return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: %w", err)
	}
	r := &Registry{byAgent: make(map[string]GatewayConfig), byID: make(map[string]GatewayConfig), http: httpClient}
	for agentID, cfg := range configs {
		agentID = strings.TrimSpace(agentID)
		cfg.ID = strings.TrimSpace(cfg.ID)
		cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
		if agentID == "" || cfg.ID == "" || cfg.URL == "" {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: agent, id, and url are required")
		}
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: invalid url for agent %s", agentID)
		}
		if _, exists := r.byID[cfg.ID]; exists {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: duplicate gateway id %s", cfg.ID)
		}
		if _, exists := r.byAgent[agentID]; exists {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: duplicate agent %s", agentID)
		}
		if err := ValidateControlToken(cfg.ControlToken); err != nil {
			return nil, fmt.Errorf("gateway %s: %w", cfg.ID, err)
		}
		r.byAgent[agentID] = cfg
		r.byID[cfg.ID] = cfg
	}
	if len(r.byAgent) == 0 {
		return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: at least one mapping is required")
	}
	return r, nil
}

func (r *Registry) ForAgent(agentID string) (appaccess.Gateway, error) {
	cfg, ok := r.byAgent[agentID]
	if !ok {
		return appaccess.Gateway{}, fmt.Errorf("no gateway configured for agent %s", agentID)
	}
	return r.gateway(cfg, cfg.URL), nil
}

func (r *Registry) ForLease(gatewayID, controlURL string) (appaccess.Gateway, error) {
	cfg, ok := r.byID[gatewayID]
	if !ok {
		return appaccess.Gateway{}, fmt.Errorf("gateway %s is no longer configured", gatewayID)
	}
	controlURL = strings.TrimRight(strings.TrimSpace(controlURL), "/")
	if controlURL == "" || controlURL != cfg.URL {
		return appaccess.Gateway{}, fmt.Errorf("gateway %s lease has no control URL", gatewayID)
	}
	return r.gateway(cfg, controlURL), nil
}

func (r *Registry) gateway(cfg GatewayConfig, controlURL string) appaccess.Gateway {
	var dataplane appaccess.Dataplane = New(controlURL, r.http, cfg.ControlToken)
	if cfg.Scoped || r.requireScope {
		dataplane = NewScoped(controlURL, r.http, cfg.ControlToken)
	}
	return appaccess.Gateway{ID: cfg.ID, ControlURL: controlURL, Dataplane: dataplane}
}

var _ appaccess.GatewayResolver = (*Registry)(nil)
