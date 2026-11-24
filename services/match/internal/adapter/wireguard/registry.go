package wireguard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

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
	mu           sync.RWMutex // guards byWorker and byID, which Replace swaps
	byWorker     map[string]GatewayConfig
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
	r := &Registry{byWorker: make(map[string]GatewayConfig), byID: make(map[string]GatewayConfig), http: httpClient}
	for worker, cfg := range configs {
		worker = strings.TrimSpace(worker)
		cfg.ID = strings.TrimSpace(cfg.ID)
		cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
		if worker == "" || cfg.ID == "" || cfg.URL == "" {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: worker, id, and url are required")
		}
		u, err := url.Parse(cfg.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: invalid url for worker %s", worker)
		}
		if _, exists := r.byID[cfg.ID]; exists {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: duplicate gateway id %s", cfg.ID)
		}
		if _, exists := r.byWorker[worker]; exists {
			return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: duplicate worker %s", worker)
		}
		if err := ValidateControlToken(cfg.ControlToken); err != nil {
			return nil, fmt.Errorf("gateway %s: %w", cfg.ID, err)
		}
		r.byWorker[worker] = cfg
		r.byID[cfg.ID] = cfg
	}
	if len(r.byWorker) == 0 {
		return nil, fmt.Errorf("SYSFIELD_GATEWAYS_JSON: at least one mapping is required")
	}
	return r, nil
}

// EmptyRegistry has no gateway yet: every lookup fails until Replace gives it the first one.
func EmptyRegistry(httpClient *http.Client) *Registry {
	return &Registry{byWorker: map[string]GatewayConfig{}, byID: map[string]GatewayConfig{}, http: httpClient}
}

// Replace swaps the whole map for the one raw describes (same rules and errors as NewRegistry). On error the
// current map stays. A lease already issued keeps resolving through ForLease only while its gateway is still
// in the new map, as before.
func (r *Registry) Replace(raw string) error {
	next, err := NewRegistry(raw, r.http)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.byWorker, r.byID = next.byWorker, next.byID
	r.mu.Unlock()
	return nil
}

func (r *Registry) ForWorker(worker string) (appaccess.Gateway, error) {
	r.mu.RLock()
	cfg, ok := r.byWorker[worker]
	r.mu.RUnlock()
	if !ok {
		return appaccess.Gateway{}, fmt.Errorf("no gateway configured for worker %s", worker)
	}
	return r.gateway(cfg, cfg.URL), nil
}

func (r *Registry) ForLease(gatewayID, controlURL string) (appaccess.Gateway, error) {
	r.mu.RLock()
	cfg, ok := r.byID[gatewayID]
	r.mu.RUnlock()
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
