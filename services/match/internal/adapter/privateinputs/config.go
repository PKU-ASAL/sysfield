// Package privateinputs loads deployment-owned credentials without adding
// plaintext to scenario bundles, application journals or public responses.
package privateinputs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

type binding struct {
	Revision string            `json:"revision"`
	Inputs   map[string]string `json:"inputs"`
}
type Config struct{ bindings map[string]binding }

var revision = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
var inputName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,127}$`)

func New(raw string) (*Config, error) {
	c := &Config{bindings: map[string]binding{}}
	if raw == "" {
		return c, nil
	}
	if len(raw) > 1<<20 {
		return nil, errors.New("private runtime input configuration too large")
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&c.bindings); err != nil || c.bindings == nil || len(c.bindings) > 256 {
		return nil, errors.New("invalid private runtime input configuration")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, errors.New("invalid trailing private runtime input data")
	}
	for assignment, b := range c.bindings {
		if assignment == "" || !revision.MatchString(b.Revision) || len(b.Inputs) == 0 || len(b.Inputs) > 64 {
			return nil, errors.New("invalid private runtime input binding")
		}
		for key, value := range b.Inputs {
			if !inputName.MatchString(key) || key == "team_index" || value == "" || len(value) > 65536 {
				return nil, errors.New("invalid private runtime input entry")
			}
		}
	}
	return c, nil
}

func (c *Config) Inputs(ctx context.Context, assignment, rev string) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, ok := c.bindings[assignment]
	if !ok {
		return nil, nil
	}
	if b.Revision != rev {
		return nil, errors.New("private runtime input revision mismatch")
	}
	out := make(map[string]string, len(b.Inputs))
	for k, v := range b.Inputs {
		out[k] = v
	}
	return out, nil
}
