package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"gopkg.in/yaml.v3"
)

// handlePublishScenario imports a scenario bundle: it decodes the path →
// base64 files map, parses the two optional competition-side YAML files, and
// hands the bundle to the publish use case. YAML parsing lives here in the
// adapter because core never touches a YAML decoder — the adapter reads the
// bundle and hands core an already-decoded map (scenario.go's package doc).
func (s *Server) handlePublishScenario(w http.ResponseWriter, r *http.Request) {
	var req publishScenarioRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	files := make(scenario.BundleFiles, len(req.Files))
	for path, encoded := range req.Files {
		content, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Errorf("httpapi: file %q is not valid base64: %w", path, err))
			return
		}
		files[path] = content
	}

	canaryVariable, err := parseCanaryVariable(files["canary.yaml"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	metadata, err := parseMetadata(files["metadata.yaml"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	rev, err := s.publisher.Publish(r.Context(), files, metadata, canaryVariable)
	if err != nil {
		if errors.Is(err, scenario.ErrIncompleteBundle) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusCreated, publishScenarioResult{RevisionID: rev.RevisionID, Digest: rev.Digest})
}

// canaryFile is the shape of canary.yaml: a single "canary" mapping carrying
// the sensitive variable name, and nothing else (docs/design/scenario-authoring.md
// 四). Missing the file or an absent variable both mean "no canary declared".
type canaryFile struct {
	Canary struct {
		Variable string `yaml:"variable"`
	} `yaml:"canary"`
}

// parseCanaryVariable extracts the canary variable name from canary.yaml. An
// absent file is not an error (canary.yaml is optional); a present-but-
// malformed file is.
func parseCanaryVariable(raw []byte) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var doc canaryFile
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", fmt.Errorf("httpapi: parse canary.yaml: %w", err)
	}
	return doc.Canary.Variable, nil
}

// parseMetadata extracts metadata.yaml's top-level string-valued keys into a
// map. An absent file is not an error (metadata.yaml is optional); nested
// values and non-string scalars are skipped, because metadata is a flat
// map[string]string in core. A present-but-malformed file is an error, for the
// same reason a malformed canary.yaml is: silently dropping an author's
// metadata would publish a revision that is missing what the author wrote.
func parseMetadata(raw []byte) (map[string]string, error) {
	if len(raw) == 0 {
		return map[string]string{}, nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("httpapi: parse metadata.yaml: %w", err)
	}
	out := make(map[string]string, len(doc))
	for key, value := range doc {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out, nil
}
