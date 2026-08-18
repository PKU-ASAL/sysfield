package scenarioverify

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	ErrInvalidManifest        = errors.New("invalid scenario verification manifest")
	ErrServiceCheckFailed     = errors.New("scenario service check failed")
	ErrNetworkCheckFailed     = errors.New("scenario network check failed")
	ErrTargetServiceUnhealthy = errors.New("network target service is unhealthy")
	ErrNodeAddressUnavailable = errors.New("scenario node address unavailable")
	ErrVerifierUnavailable    = errors.New("scenario verifier unavailable")
)

const (
	ManifestVersion          = 1
	ExpectationAllow         = "allow"
	ExpectationDeny          = "deny"
	TargetAddressPlaceholder = "${TARGET_ADDRESS}"
	maxChecks                = 128
	maxArgv                  = 32
	maxArgumentBytes         = 1024
	maxArgvBytes             = 8192
	maxTimeoutSeconds        = 120
	maxMatcherBytes          = 256
)

var identityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type Manifest struct {
	Version       int            `yaml:"version"`
	ServiceChecks []ServiceCheck `yaml:"service_checks"`
	NetworkChecks []NetworkCheck `yaml:"network_checks"`
}

type ServiceCheck struct {
	Name             string   `yaml:"name"`
	Node             string   `yaml:"node"`
	Argv             []string `yaml:"argv"`
	ExpectedExitCode int      `yaml:"expected_exit_code"`
	TimeoutSeconds   int      `yaml:"timeout_seconds"`
}

type NetworkCheck struct {
	Name             string          `yaml:"name"`
	SourceNode       string          `yaml:"source_node"`
	TargetNode       string          `yaml:"target_node"`
	TargetService    string          `yaml:"target_service"`
	Expectation      string          `yaml:"expectation"`
	Argv             []string        `yaml:"argv"`
	ExpectedExitCode int             `yaml:"expected_exit_code"`
	TimeoutSeconds   int             `yaml:"timeout_seconds"`
	FailureMatcher   *FailureMatcher `yaml:"failure_matcher,omitempty"`
}

type FailureMatcher struct {
	Stream   string `yaml:"stream"`
	Contains string `yaml:"contains"`
}

func (m Manifest) Validate() error {
	if m.Version != ManifestVersion || len(m.ServiceChecks) == 0 || len(m.ServiceChecks) > maxChecks || len(m.NetworkChecks) == 0 || len(m.NetworkChecks) > maxChecks {
		return ErrInvalidManifest
	}
	services := make(map[string]ServiceCheck, len(m.ServiceChecks))
	names := make(map[string]struct{}, len(m.ServiceChecks)+len(m.NetworkChecks))
	for _, check := range m.ServiceChecks {
		if !validIdentity(check.Name) || !validIdentity(check.Node) || !validCommand(check.Argv, check.ExpectedExitCode, check.TimeoutSeconds) {
			return ErrInvalidManifest
		}
		if _, exists := names[check.Name]; exists {
			return ErrInvalidManifest
		}
		names[check.Name] = struct{}{}
		services[check.Name] = check
	}
	for _, check := range m.NetworkChecks {
		if !validIdentity(check.Name) || !validIdentity(check.SourceNode) || !validIdentity(check.TargetNode) || !validIdentity(check.TargetService) || !validCommand(check.Argv, check.ExpectedExitCode, check.TimeoutSeconds) {
			return ErrInvalidManifest
		}
		if check.Expectation != ExpectationAllow && check.Expectation != ExpectationDeny {
			return ErrInvalidManifest
		}
		if (check.Expectation == ExpectationAllow && check.ExpectedExitCode != 0) || (check.Expectation == ExpectationDeny && check.ExpectedExitCode == 0) {
			return ErrInvalidManifest
		}
		if check.Expectation == ExpectationAllow && check.FailureMatcher != nil {
			return ErrInvalidManifest
		}
		if check.Expectation == ExpectationDeny && !validFailureMatcher(check.FailureMatcher) {
			return ErrInvalidManifest
		}
		if _, exists := names[check.Name]; exists {
			return ErrInvalidManifest
		}
		names[check.Name] = struct{}{}
		service, exists := services[check.TargetService]
		if !exists || service.Node != check.TargetNode || !argvContains(check.Argv, TargetAddressPlaceholder) {
			return ErrInvalidManifest
		}
	}
	return nil
}

func validFailureMatcher(matcher *FailureMatcher) bool {
	if matcher == nil || (matcher.Stream != "stdout" && matcher.Stream != "stderr") {
		return false
	}
	return matcher.Contains != "" && len(matcher.Contains) <= maxMatcherBytes && strings.IndexByte(matcher.Contains, 0) < 0
}

func (m Manifest) ValidateNodes(nodes []string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	declared := make(map[string]struct{}, len(nodes))
	for _, node := range nodes {
		if !validIdentity(node) {
			return ErrInvalidManifest
		}
		declared[node] = struct{}{}
	}
	for _, check := range m.ServiceChecks {
		if _, exists := declared[check.Node]; !exists {
			return fmt.Errorf("%w: service check references undeclared node", ErrInvalidManifest)
		}
	}
	for _, check := range m.NetworkChecks {
		if _, exists := declared[check.SourceNode]; !exists {
			return fmt.Errorf("%w: network check references undeclared source node", ErrInvalidManifest)
		}
		if _, exists := declared[check.TargetNode]; !exists {
			return fmt.Errorf("%w: network check references undeclared target node", ErrInvalidManifest)
		}
	}
	return nil
}

func validIdentity(value string) bool { return identityPattern.MatchString(value) }

func validCommand(argv []string, exitCode, timeout int) bool {
	if len(argv) == 0 || len(argv) > maxArgv || exitCode < 0 || exitCode > 255 || timeout < 1 || timeout > maxTimeoutSeconds {
		return false
	}
	total := 0
	for _, argument := range argv {
		if argument == "" || len(argument) > maxArgumentBytes || strings.IndexByte(argument, 0) >= 0 {
			return false
		}
		total += len(argument)
	}
	return total <= maxArgvBytes
}

func argvContains(argv []string, value string) bool {
	for _, argument := range argv {
		if strings.Contains(argument, value) {
			return true
		}
	}
	return false
}
