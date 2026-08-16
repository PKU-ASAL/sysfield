package config

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	DatabaseURL             string
	SysboxURL               string
	SysboxAgentID           string
	SysboxToken             string
	ListenAddress           string
	Mode                    string
	HTTPTimeout             time.Duration
	WorkerConcurrency       int
	ArtifactDirectory       string
	SecretDirectory         string
	SecretMasterKey         []byte
	AnsiblePlaybook         string
	AnsiblePluginDirectory  string
	AnsibleTempDirectory    string
	AnsibleTimeout          time.Duration
	AnsibleMaxOutputBytes   int64
	NetworkAddressSpace     netip.Prefix
	NetworkSubnetBits       int
	NetworkLeaseCooldown    time.Duration
	NetworkReservedCIDRs    []netip.Prefix
	IngressInterface        string
	IngressEndpoint         string
	IngressGatewayPublicKey string
	IngressHelperSocket     string
}

func Load(modeOverride string) (Config, error) {
	var err error
	cfg := Config{
		DatabaseURL: os.Getenv("CYBERFIELD_DATABASE_URL"), SysboxURL: os.Getenv("CYBERFIELD_SYSBOX_URL"),
		SysboxAgentID: os.Getenv("CYBERFIELD_SYSBOX_AGENT_ID"), ListenAddress: envOr("CYBERFIELD_LISTEN_ADDRESS", "127.0.0.1:9880"),
		Mode: envOr("CYBERFIELD_MODE", "all"), HTTPTimeout: 30 * time.Second, WorkerConcurrency: 4, ArtifactDirectory: envOr("CYBERFIELD_ARTIFACT_DIRECTORY", "./data/artifacts"),
		SecretDirectory:     os.Getenv("CYBERFIELD_SECRET_DIRECTORY"),
		NetworkAddressSpace: netip.MustParsePrefix("10.0.0.0/8"), NetworkSubnetBits: 24, NetworkLeaseCooldown: 10 * time.Minute,
		IngressInterface: envOr("CYBERFIELD_INGRESS_INTERFACE", "wg-cyberfield"), IngressEndpoint: os.Getenv("CYBERFIELD_INGRESS_ENDPOINT"), IngressGatewayPublicKey: os.Getenv("CYBERFIELD_INGRESS_GATEWAY_PUBLIC_KEY"),
		IngressHelperSocket: os.Getenv("CYBERFIELD_INGRESS_HELPER_SOCKET"),
	}
	if modeOverride != "" {
		cfg.Mode = modeOverride
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("CYBERFIELD_DATABASE_URL is required")
	}
	if cfg.ArtifactDirectory == "" {
		return Config{}, fmt.Errorf("CYBERFIELD_ARTIFACT_DIRECTORY is required")
	}
	if raw := os.Getenv("CYBERFIELD_NETWORK_ADDRESS_SPACE"); raw != "" {
		cfg.NetworkAddressSpace, err = netip.ParsePrefix(raw)
	}
	if err != nil || !cfg.NetworkAddressSpace.IsValid() || !cfg.NetworkAddressSpace.Addr().Is4() || cfg.NetworkAddressSpace != cfg.NetworkAddressSpace.Masked() {
		return Config{}, fmt.Errorf("CYBERFIELD_NETWORK_ADDRESS_SPACE must be a masked IPv4 prefix")
	}
	if raw := os.Getenv("CYBERFIELD_NETWORK_SUBNET_BITS"); raw != "" {
		cfg.NetworkSubnetBits, err = strconv.Atoi(raw)
	}
	if err != nil || cfg.NetworkSubnetBits != 24 || cfg.NetworkSubnetBits <= cfg.NetworkAddressSpace.Bits() {
		return Config{}, fmt.Errorf("CYBERFIELD_NETWORK_SUBNET_BITS must be 24 and more specific than the address space")
	}
	if raw := os.Getenv("CYBERFIELD_NETWORK_LEASE_COOLDOWN"); raw != "" {
		cfg.NetworkLeaseCooldown, err = time.ParseDuration(raw)
	}
	if raw := os.Getenv("CYBERFIELD_NETWORK_RESERVED_CIDRS"); raw != "" {
		for _, item := range strings.Split(raw, ",") {
			p, parseErr := netip.ParsePrefix(strings.TrimSpace(item))
			if parseErr != nil || !p.IsValid() || !p.Addr().Is4() || p != p.Masked() {
				return Config{}, fmt.Errorf("CYBERFIELD_NETWORK_RESERVED_CIDRS contains invalid prefix")
			}
			if p.Overlaps(cfg.NetworkAddressSpace) {
				return Config{}, fmt.Errorf("CYBERFIELD_NETWORK_RESERVED_CIDRS overlaps network address space")
			}
			cfg.NetworkReservedCIDRs = append(cfg.NetworkReservedCIDRs, p)
		}
	}
	if err != nil || cfg.NetworkLeaseCooldown <= 0 {
		return Config{}, fmt.Errorf("CYBERFIELD_NETWORK_LEASE_COOLDOWN must be positive")
	}
	if raw := os.Getenv("CYBERFIELD_HTTP_TIMEOUT"); raw != "" {
		cfg.HTTPTimeout, err = time.ParseDuration(raw)
		if err != nil || cfg.HTTPTimeout <= 0 {
			return Config{}, fmt.Errorf("CYBERFIELD_HTTP_TIMEOUT must be positive")
		}
	}
	if raw := os.Getenv("CYBERFIELD_WORKER_CONCURRENCY"); raw != "" {
		cfg.WorkerConcurrency, err = strconv.Atoi(raw)
		if err != nil || cfg.WorkerConcurrency <= 0 {
			return Config{}, fmt.Errorf("CYBERFIELD_WORKER_CONCURRENCY must be positive")
		}
	}
	if cfg.Mode != "api" && cfg.Mode != "worker" && cfg.Mode != "all" {
		return Config{}, fmt.Errorf("CYBERFIELD_MODE must be api, worker, or all")
	}
	if cfg.Mode != "api" {
		if cfg.SecretDirectory == "" {
			return Config{}, fmt.Errorf("CYBERFIELD_SECRET_DIRECTORY is required")
		}
		raw := os.Getenv("CYBERFIELD_SECRET_MASTER_KEY")
		decoded, decodeErr := base64.StdEncoding.DecodeString(raw)
		if decodeErr != nil || len(decoded) != 32 {
			return Config{}, fmt.Errorf("CYBERFIELD_SECRET_MASTER_KEY must be padded base64 encoding of 32 bytes")
		}
		cfg.SecretMasterKey = decoded
		parsed, parseErr := url.Parse(cfg.SysboxURL)
		if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, fmt.Errorf("CYBERFIELD_SYSBOX_URL must be an HTTP(S) URL")
		}
		cfg.SysboxToken = os.Getenv("CYBERFIELD_SYSBOX_TOKEN")
		if cfg.SysboxToken == "" {
			return Config{}, fmt.Errorf("CYBERFIELD_SYSBOX_TOKEN is required")
		}
		cfg.AnsiblePlaybook = envOr("CYBERFIELD_ANSIBLE_PLAYBOOK", "ansible-playbook")
		cfg.AnsibleTimeout = 15 * time.Minute
		cfg.AnsibleMaxOutputBytes = 1 << 20
		pluginDefault, _ := filepath.Abs("packages/ansible-connection/src/cyberfield_ansible/plugins/connection")
		tempDefault, _ := filepath.Abs("data/ansible-runs")
		cfg.AnsiblePluginDirectory = envOr("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY", pluginDefault)
		cfg.AnsibleTempDirectory = envOr("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY", tempDefault)
		if cfg.AnsiblePlaybook == "" {
			return Config{}, fmt.Errorf("CYBERFIELD_ANSIBLE_PLAYBOOK is required")
		}
		if !filepath.IsAbs(cfg.AnsiblePluginDirectory) {
			return Config{}, fmt.Errorf("CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY must be absolute")
		}
		if !filepath.IsAbs(cfg.AnsibleTempDirectory) {
			return Config{}, fmt.Errorf("CYBERFIELD_ANSIBLE_TEMP_DIRECTORY must be absolute")
		}
		if raw := os.Getenv("CYBERFIELD_ANSIBLE_TIMEOUT"); raw != "" {
			cfg.AnsibleTimeout, err = time.ParseDuration(raw)
		}
		if err != nil || cfg.AnsibleTimeout <= 0 || cfg.AnsibleTimeout > time.Hour {
			return Config{}, fmt.Errorf("CYBERFIELD_ANSIBLE_TIMEOUT must be positive and at most 1h")
		}
		if raw := os.Getenv("CYBERFIELD_ANSIBLE_MAX_OUTPUT_BYTES"); raw != "" {
			cfg.AnsibleMaxOutputBytes, err = strconv.ParseInt(raw, 10, 64)
		}
		if err != nil || cfg.AnsibleMaxOutputBytes < 1024 || cfg.AnsibleMaxOutputBytes > 16<<20 {
			return Config{}, fmt.Errorf("CYBERFIELD_ANSIBLE_MAX_OUTPUT_BYTES must be between 1024 and 16777216")
		}
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
