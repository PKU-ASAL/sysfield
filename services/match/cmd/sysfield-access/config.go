package main

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// config is everything the process needs, read from the environment with
// plain os.Getenv — no config framework. Defaults make a local run work: the
// control plane reaches the HTTP API on :39881, and peers reach the tunnel on
// 127.0.0.1:39820 (override SYSFIELD_WG_ENDPOINT with the host-reachable
// address when running inside Docker with host networking).
type config struct {
	controlToken  string
	privateKeyHex string // 64 hex chars; empty means generate one at startup
	listenAddr    string // HTTP control address sysfield-match talks to
	endpoint      string // advertised WireGuard endpoint for peers
	wgPort        uint16 // UDP port the device binds, taken from the endpoint
	tunName       string // TUN interface name this deployment owns
	forwardPolicy forwardPolicy
}

// defaultTUNName is the interface every deployment used before the name became
// configurable. A host that already runs its own cfwg0 (another instance, a VPN)
// picks a free name with SYSFIELD_WG_TUN_NAME instead of colliding.
const defaultTUNName = "cfwg0"

// tunNamePattern is the kernel's interface-name budget: IFNAMSIZ (16) includes
// the terminating NUL, so at most 15 characters.
var tunNamePattern = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9_.-]{0,14}\z`)

// parseTUNName validates SYSFIELD_WG_TUN_NAME. The name reaches `ip link`,
// iptables rules and the WireGuard device, so a bad value must fail at startup
// rather than after half the rules are installed.
func parseTUNName(value string) (string, error) {
	if value == "" {
		return defaultTUNName, nil
	}
	if !tunNamePattern.MatchString(value) {
		return "", fmt.Errorf("SYSFIELD_WG_TUN_NAME: %q is not a valid interface name (1-15 characters, letters, digits, '_', '.', '-')", value)
	}
	return value, nil
}

// forwardPolicy controls where the data plane installs its FORWARD accept rule
// on the host. The right chain depends on the host, so the operator picks the
// strategy; auto (the default) probes and degrades, and none opts out entirely.
type forwardPolicy string

const (
	forwardAuto       forwardPolicy = "auto"        // DOCKER-USER if present, else FORWARD
	forwardDockerUser forwardPolicy = "docker-user" // require DOCKER-USER, else error
	forwardChain      forwardPolicy = "forward"     // FORWARD chain directly
	forwardNone       forwardPolicy = "none"        // do not touch the firewall
)

// parseForwardPolicy maps the SYSFIELD_WG_FORWARD_POLICY value (empty means
// auto) onto a valid policy, rejecting unknown values so a typo is a loud
// startup error rather than a silently-wrong chain.
func parseForwardPolicy(s string) (forwardPolicy, error) {
	switch forwardPolicy(s) {
	case forwardAuto, forwardDockerUser, forwardChain, forwardNone:
		return forwardPolicy(s), nil
	case "":
		return forwardAuto, nil
	default:
		return "", fmt.Errorf("SYSFIELD_WG_FORWARD_POLICY: unknown value %q (want auto|docker-user|forward|none)", s)
	}
}

// allowEphemeralIdentityEnv opts a throwaway local run into generating a
// data-plane identity at startup. Every peer config already handed out pins the
// server public key, so a fresh identity invalidates all of them: the handshake
// fails and replayed peers cannot bring anyone back. Opting in is therefore
// explicit, never a silent default.
const allowEphemeralIdentityEnv = "SYSFIELD_WG_ALLOW_EPHEMERAL_IDENTITY"

// parseAllowEphemeralIdentity accepts only an exact "true", so a typo cannot be
// read as permission to run with a throwaway identity.
func parseAllowEphemeralIdentity(value string) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("%s: unknown value %q (want true)", allowEphemeralIdentityEnv, value)
	}
}

func loadConfig() (config, error) {
	token := os.Getenv("SYSFIELD_WG_CONTROL_TOKEN")
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return config{}, fmt.Errorf("SYSFIELD_WG_CONTROL_TOKEN must contain at least 32 characters without whitespace")
	}
	privateKeyHex := os.Getenv("SYSFIELD_WG_PRIVATE_KEY")
	allowEphemeral, err := parseAllowEphemeralIdentity(os.Getenv(allowEphemeralIdentityEnv))
	if err != nil {
		return config{}, err
	}
	if privateKeyHex == "" && !allowEphemeral {
		return config{}, fmt.Errorf("SYSFIELD_WG_PRIVATE_KEY must be a fixed 64-hex-char identity (generate with `openssl rand -hex 32`); set %s=true only for a throwaway run, which invalidates every config already handed out", allowEphemeralIdentityEnv)
	}
	endpoint := getenv("SYSFIELD_WG_ENDPOINT", "127.0.0.1:39820")
	host, portStr, err := net.SplitHostPort(endpoint)
	if err != nil {
		return config{}, fmt.Errorf("SYSFIELD_WG_ENDPOINT: want host:port: %w", err)
	}
	if host == "" {
		return config{}, fmt.Errorf("SYSFIELD_WG_ENDPOINT: host must not be empty")
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return config{}, fmt.Errorf("SYSFIELD_WG_ENDPOINT: invalid port %q", portStr)
	}

	policy, err := parseForwardPolicy(getenv("SYSFIELD_WG_FORWARD_POLICY", "auto"))
	if err != nil {
		return config{}, err
	}
	name, err := parseTUNName(os.Getenv("SYSFIELD_WG_TUN_NAME"))
	if err != nil {
		return config{}, err
	}

	return config{
		controlToken:  token,
		privateKeyHex: privateKeyHex,
		listenAddr:    getenv("SYSFIELD_WG_LISTEN_ADDR", ":39881"),
		endpoint:      endpoint,
		wgPort:        uint16(port),
		tunName:       name,
		forwardPolicy: policy,
	}, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
