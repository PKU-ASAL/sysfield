package observation

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type SourceMode string

const (
	SourceModeHostAgent SourceMode = "host_agent"
	SourceModeInGuest   SourceMode = "in_guest"
	SourceModeGateway   SourceMode = "gateway"
	SourceModeSidecar   SourceMode = "sidecar"
)

type SourceScope string

const (
	SourceScopeSandbox SourceScope = "sandbox"
	SourceScopeNode    SourceScope = "node"
)

type Manifest struct {
	Version int                 `yaml:"version"`
	Sources []SourceDeclaration `yaml:"sources"`
}

type SourceDeclaration struct {
	ID                  string      `yaml:"id"`
	Type                SourceType  `yaml:"type"`
	Mode                SourceMode  `yaml:"mode"`
	Scope               SourceScope `yaml:"scope"`
	Node                string      `yaml:"node,omitempty"`
	Required            bool        `yaml:"required"`
	ExternalRefTemplate string      `yaml:"external_ref_template"`
}

type SandboxBinding struct {
	CompetitionID, TeamID, ChallengeID, AssignmentID string
	SandboxID                                        string
	Generation                                       int64
	Manifest                                         Manifest
	StartedAt, UpdatedAt                             time.Time
}

var observationIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

func ParseManifest(raw []byte) (Manifest, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, ErrInvalidSource
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Manifest{}, ErrInvalidSource
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return manifest, nil
}

func (m Manifest) Validate() error {
	if m.Version != 1 || len(m.Sources) == 0 || len(m.Sources) > 32 {
		return ErrInvalidSource
	}
	seen := map[string]bool{}
	for _, source := range m.Sources {
		if !observationIDPattern.MatchString(source.ID) || seen[source.ID] || !validObservationSourceType(source.Type) || !validSourceMode(source.Mode) || !validSourceScope(source.Scope) || !validExternalRefTemplate(source.ExternalRefTemplate) {
			return ErrInvalidSource
		}
		if source.Scope == SourceScopeNode && !observationIDPattern.MatchString(source.Node) {
			return ErrInvalidSource
		}
		if source.Scope == SourceScopeSandbox && source.Node != "" {
			return ErrInvalidSource
		}
		seen[source.ID] = true
	}
	return nil
}

func validObservationSourceType(value SourceType) bool {
	switch value {
	case SourceLLMGateway, SourceSysArmor, SourceFalco, SourceTetragon, SourceFlow, SourcePCAP, SourceServiceLog, SourceAgentTrajectory, SourceSyscallTrace:
		return true
	default:
		return false
	}
}

func validSourceMode(value SourceMode) bool {
	switch value {
	case SourceModeHostAgent, SourceModeInGuest, SourceModeGateway, SourceModeSidecar:
		return true
	default:
		return false
	}
}

func validSourceScope(value SourceScope) bool {
	return value == SourceScopeSandbox || value == SourceScopeNode
}

func validExternalRefTemplate(value string) bool {
	if value == "" || len(value) > 1024 || strings.IndexByte(value, 0) >= 0 {
		return false
	}
	return strings.HasPrefix(value, "tetragon://") ||
		strings.HasPrefix(value, "sysarmor://") ||
		strings.HasPrefix(value, "falco://") ||
		strings.HasPrefix(value, "loki://") ||
		strings.HasPrefix(value, "elastic://") ||
		strings.HasPrefix(value, "clickhouse://") ||
		strings.HasPrefix(value, "https://")
}

func renderExternalRef(template string, binding SandboxBinding, declaration SourceDeclaration) string {
	replacements := map[string]string{
		"{{ competition_id }}": binding.CompetitionID,
		"{{ team_id }}":        binding.TeamID,
		"{{ challenge_id }}":   binding.ChallengeID,
		"{{ assignment_id }}":  binding.AssignmentID,
		"{{ sandbox_id }}":     binding.SandboxID,
		"{{ generation }}":     strconv.FormatInt(binding.Generation, 10),
		"{{ source_id }}":      declaration.ID,
		"{{ node_id }}":        declaration.Node,
	}
	out := template
	for key, value := range replacements {
		out = strings.ReplaceAll(out, key, value)
	}
	return out
}
