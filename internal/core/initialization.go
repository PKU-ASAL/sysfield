package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"
)

func (d GeneratedValueDefinition) Digest() (string, error) {
	raw, err := json.Marshal(struct {
		Key, Purpose, ExposeAs, Type string
		Bytes                        int
		Format                       string
	}{d.Key, d.Purpose, d.ExposeAs, d.Generator.Type, d.Generator.Bytes, d.Generator.Format})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

type GeneratedValueState string

const (
	GeneratedValueActive  GeneratedValueState = "active"
	GeneratedValueRetired GeneratedValueState = "retired"
)

type GeneratedValueInstance struct {
	ID               string
	SandboxID        string
	Generation       int64
	DefinitionKey    string
	Purpose          string
	SecretRef        string
	Digest           string
	DefinitionDigest string
	State            GeneratedValueState
	CreatedAt        time.Time
	RetiredAt        time.Time
}

func (v GeneratedValueInstance) TupleKey() string {
	return fmt.Sprintf("%s/%d/%s", v.SandboxID, v.Generation, v.DefinitionKey)
}

type Initialization struct {
	ID             string
	SandboxID      string
	Generation     int64
	RevisionID     string
	BundleDigest   string
	State          string
	Version        int64
	Attempt        int
	LastErrorClass string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type InitializationManifest struct {
	Version        int                        `yaml:"version"`
	Adapter        string                     `yaml:"adapter"`
	Playbook       string                     `yaml:"playbook"`
	TimeoutSeconds int                        `yaml:"timeout_seconds"`
	Values         []GeneratedValueDefinition `yaml:"values"`
	Verifications  []VerificationDefinition   `yaml:"verifications"`
}
type GeneratedValueDefinition struct {
	Key       string               `yaml:"key"`
	Purpose   string               `yaml:"purpose"`
	Generator RandomTokenGenerator `yaml:"generator"`
	ExposeAs  string               `yaml:"expose_as"`
}

func (d GeneratedValueDefinition) Validate() error {
	if !safeInitializationName.MatchString(d.Key) || !safeInitializationName.MatchString(d.ExposeAs) {
		return fmt.Errorf("invalid generated value identity")
	}
	if d.Purpose != "canary" && d.Purpose != "credential" && d.Purpose != "opaque" {
		return fmt.Errorf("invalid generated value purpose")
	}
	g := d.Generator
	if g.Type != "random_token" || g.Bytes < 24 || g.Bytes > 1024 || len(g.Format) > 256 || strings.Count(g.Format, "%s") > 1 || strings.Contains(strings.ReplaceAll(g.Format, "%s", ""), "%") {
		return fmt.Errorf("invalid random token generator")
	}
	if g.Format != "" && strings.Count(g.Format, "%s") != 1 {
		return fmt.Errorf("invalid random token format")
	}
	return nil
}

type RandomTokenGenerator struct {
	Type   string `yaml:"type"`
	Bytes  int    `yaml:"bytes"`
	Format string `yaml:"format"`
}
type VerificationDefinition struct {
	Key  string   `yaml:"key"`
	Type string   `yaml:"type"`
	Node string   `yaml:"node"`
	Argv []string `yaml:"argv"`
}

var safeInitializationName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (m InitializationManifest) Validate(nodes []string) error {
	if m.Version != 1 || m.Adapter != "ansible" || !safeRelativePath(m.Playbook) || m.TimeoutSeconds < 0 || m.TimeoutSeconds > 3600 {
		return fmt.Errorf("invalid initialization manifest header")
	}
	nodeSet := map[string]bool{}
	for _, n := range nodes {
		nodeSet[n] = true
	}
	keys, exposed := map[string]bool{}, map[string]bool{}
	canaries := map[string]bool{}
	for _, v := range m.Values {
		if err := v.Validate(); err != nil {
			return err
		}
		if !safeInitializationName.MatchString(v.Key) || keys[v.Key] || !safeInitializationName.MatchString(v.ExposeAs) || exposed[v.ExposeAs] {
			return fmt.Errorf("invalid or duplicate generated value")
		}
		keys[v.Key] = true
		exposed[v.ExposeAs] = true
		if v.Purpose == "canary" {
			if v.Generator.Bytes < 24 {
				return fmt.Errorf("canary requires at least 24 bytes")
			}
			canaries[v.Key] = true
		}
	}
	verified := map[string]bool{}
	for _, v := range m.Verifications {
		if v.Type != "command_digest" || !keys[v.Key] || !nodeSet[v.Node] || len(v.Argv) == 0 || v.Argv[0] == "" || verified[v.Key] {
			return fmt.Errorf("invalid verification")
		}
		verified[v.Key] = true
	}
	for key := range canaries {
		if !verified[key] {
			return fmt.Errorf("canary %q requires verification", key)
		}
	}
	return nil
}
func safeRelativePath(name string) bool {
	return name != "" && !strings.ContainsRune(name, '\x00') && !strings.HasPrefix(name, "/") && path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../")
}
