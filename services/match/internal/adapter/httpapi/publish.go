package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"gopkg.in/yaml.v3"
)

// handlePublishScenario imports a scenario bundle: it decodes the path →
// base64 files map, parses the competition-side YAML files, and
// hands the bundle to the publish use case. YAML parsing lives here in the
// adapter because core never touches a YAML decoder — the adapter reads the
// bundle and hands core an already-decoded map (scenario.go's package doc).
func (s *Server) handlePublishScenario(w http.ResponseWriter, r *http.Request) {
	var req publishScenarioRequest
	// The limit covers the complete JSON body, including Base64 and whitespace.
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	err := decoder.Decode(&req)
	if err == nil {
		var extra json.RawMessage
		if tailErr := decoder.Decode(&extra); tailErr != io.EOF {
			err = tailErr
			if err == nil {
				err = errors.New("expected a single JSON object")
			}
		}
	}
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, userError("赛题上传请求体不能超过 64 MiB"))
		} else {
			writeError(w, http.StatusBadRequest, err)
		}
		return
	}

	files := make(scenario.BundleFiles, len(req.Files))
	for path, encoded := range req.Files {
		content, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			writeError(w, http.StatusBadRequest, userError(fmt.Sprintf("文件 %s 编码有误", path)))
			return
		}
		files[path] = content
	}

	if err := scenario.ValidatePaths(files); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	canaryFlags, err := parseCanaryFlags(files["canary.yaml"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	metadata, err := parseMetadata(files["metadata.yaml"])
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if _, err := scenario.ParseVisibility(metadata); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// sla.yaml is the scenario's service-availability declaration, stored
	// verbatim under metadata["sla"] so the SLA collector can resolve it back
	// from a topology's short. It is optional: a scenario without one simply has
	// no SLA to probe. Its shape is nested (external/internal), so it cannot go
	// through parseMetadata, which keeps only flat string-valued keys.
	if slaRaw, ok := files["sla.yaml"]; ok && len(slaRaw) > 0 {
		metadata["sla"] = string(slaRaw)
	}

	rev, err := s.publisher.Publish(r.Context(), files, metadata, canaryFlags)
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

func (s *Server) handleRemoveScenarios(w http.ResponseWriter, r *http.Request) {
	var req removeScenariosRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.RevisionIDs) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: remove scenarios requires at least one revision_id"))
		return
	}

	seen := make(map[string]struct{}, len(req.RevisionIDs))
	for _, revisionID := range req.RevisionIDs {
		if strings.TrimSpace(revisionID) == "" {
			writeError(w, http.StatusBadRequest, errors.New("httpapi: revision_id must not be empty"))
			return
		}
		if _, duplicate := seen[revisionID]; duplicate {
			writeError(w, http.StatusBadRequest, fmt.Errorf("httpapi: duplicate revision_id %q", revisionID))
			return
		}
		seen[revisionID] = struct{}{}
	}

	if err := s.scenarios.DeleteScenarios(r.Context(), req.RevisionIDs); err != nil {
		switch {
		case errors.Is(err, scenario.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, scenario.ErrInUse):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, removeScenariosResult{Removed: req.RevisionIDs})
}

// canaryFile is the shape of canary.yaml: a "canary" mapping carrying the
// scored flag list and, separately, the non-scored apply inputs. Missing the
// file means "no canary declared".
//
// inputs exist because secret://input/<name> resolves from the apply's inputs
// map, and that map is populated from exactly what canary.yaml declares. A
// bundle that needs a deployment secret in a provisioner environment (a domain
// recovery password, say) has to name it here or the reference never resolves.
// An input is not an objective: score 0 keeps it out of the board and out of
// scoring, while the value still materialises at apply time.
type canaryFile struct {
	Canary struct {
		Flags  []campaign.FlagSpec `yaml:"flags"`
		Inputs []campaign.FlagSpec `yaml:"inputs"`
	} `yaml:"canary"`
}

// parseCanaryFlags extracts the flag list from canary.yaml. An absent file is
// not an error (canary.yaml is optional); a present-but-malformed file is.
//
// Non-scored inputs are folded into the same list so the apply-input builder
// injects them; their Name is the only field that matters and their Value is
// zero, which keeps them off the scoring board.
func parseCanaryFlags(raw []byte) ([]campaign.FlagSpec, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var doc canaryFile
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, userError("canary.yaml 格式有误")
	}
	combined := make([]campaign.FlagSpec, 0, len(doc.Canary.Flags)+len(doc.Canary.Inputs))
	combined = append(combined, doc.Canary.Flags...)
	for _, input := range doc.Canary.Inputs {
		input.Value = 0
		combined = append(combined, input)
	}
	return combined, nil
}

// parseMetadata validates supplied metadata; publication additionally requires explicit visibility.
func parseMetadata(raw []byte) (map[string]string, error) {
	if raw == nil {
		return map[string]string{}, nil
	}
	var doc map[string]any
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&doc); err != nil || doc == nil {
		return nil, userError("metadata.yaml 格式有误：请填写字段与值组成的 YAML 对象")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, userError("metadata.yaml 只能包含一个 YAML 文档")
	}
	for _, key := range []string{"name", "difficulty", "description", "task_low", "task_mid", "task_high"} {
		value, exists := doc[key]
		if !exists {
			if key == "task_low" {
				return nil, userError("metadata.yaml 缺少 task_low")
			}
			continue
		}
		text, ok := value.(string)
		if !ok {
			return nil, userError(fmt.Sprintf("metadata.yaml 的 %s 字段必须是文本", key))
		}
		if (key == "name" || key == "difficulty" || key == "task_low") && strings.TrimSpace(text) == "" {
			return nil, userError(fmt.Sprintf("metadata.yaml 的 %s 字段不能为空", key))
		}
	}
	if value, exists := doc["substrate"]; exists {
		if value != "docker" && value != "firecracker" && value != "mixed" && value != "libvirt" {
			return nil, userError("metadata.yaml 的 substrate 必须是 docker、firecracker、libvirt 或 mixed")
		}
	}
	out := make(map[string]string, len(doc))
	for key, value := range doc {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out, nil
}

// handleGetScenarioByShort serves GET /v1/scenarios two ways. With ?short= it
// resolves a topology name's 8-hex short back to its scenario and returns that
// scenario's SLA declaration — the sla-collector's reverse-look-up. Without
// ?short= it returns the published-scenario list, which the management console's
// build form uses to offer scenarios as checkable choices. Walking the
// scenarios table on every request is fine — it is small, and the collector
// polls on a 30s cadence.
func (s *Server) handleGetScenarioByShort(w http.ResponseWriter, r *http.Request) {
	revs, err := s.scenarios.ListScenarios(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	short := r.URL.Query().Get("short")
	if short == "" {
		writeJSON(w, http.StatusOK, scenarioList{Scenarios: scenarioSummaries(revs)})
		return
	}

	for _, rev := range revs {
		if campaign.ShortRevisionID(rev.RevisionID) == short {
			writeJSON(w, http.StatusOK, scenarioByShortResult{RevisionID: rev.RevisionID, SLA: rev.Metadata["sla"]})
			return
		}
	}
	writeError(w, http.StatusNotFound, fmt.Errorf("httpapi: no scenario with short %q", short))
}

// scenarioSummaries preserves each immutable revision, including same-name
// variants and historical versions. A display name is not a scenario identity.
func scenarioSummaries(revs []scenario.Revision) []scenarioSummary {
	summaries := make([]scenarioSummary, 0, len(revs))
	for _, rev := range revs {
		substrate := rev.Metadata["substrate"]
		// Old extensions may use other values; never infer capabilities from names.
		if substrate != "docker" && substrate != "firecracker" && substrate != "mixed" && substrate != "libvirt" {
			substrate = ""
		}
		summaries = append(summaries, scenarioSummary{
			RevisionID:  rev.RevisionID,
			Name:        rev.Metadata["name"],
			Difficulty:  rev.Metadata["difficulty"],
			Substrate:   substrate,
			PublishedAt: rev.PublishedAt,
		})
	}
	return summaries
}

// handleGetScenario returns one scenario's full metadata plus its declared
// flags, keyed by the content-addressed revision id. It backs a scoring
// platform's challenge bootstrap: everything needed to build one challenge per
// flag lives here, so the bootstrap no longer reads scenario YAML off disk.
func (s *Server) handleGetScenario(w http.ResponseWriter, r *http.Request) {
	revisionID := r.PathValue("revision_id")

	rev, flags, err := s.scenarios.GetScenario(r.Context(), revisionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if rev.RevisionID == "" {
		writeError(w, http.StatusNotFound, fmt.Errorf("httpapi: no scenario with revision %q", revisionID))
		return
	}

	out := scenarioDetail{
		RevisionID:  rev.RevisionID,
		Name:        rev.Metadata["name"],
		Difficulty:  rev.Metadata["difficulty"],
		Description: rev.Metadata["description"],
		TaskLow:     rev.Metadata["task_low"],
		TaskMid:     rev.Metadata["task_mid"],
		TaskHigh:    rev.Metadata["task_high"],
		Flags:       make([]scenarioFlag, 0, len(flags)),
	}
	for _, f := range flags {
		out.Flags = append(out.Flags, scenarioFlag{Name: f.Name, Node: f.Node, Value: f.Value})
	}
	p := authentication.Principal(r.Context())
	if !p.IsAdmin() && p.Kind != identity.Service {
		c, err := s.campaigns.GetCampaignDetail(r.Context(), p.CampaignID)
		if err != nil {
			writeError(w, 503, err)
			return
		}
		out.Flags = nil
		disclosure := c.Campaign.Disclosure
		if disclosure == "mid" && out.TaskMid == "" || disclosure == "high" && out.TaskHigh == "" {
			disclosure = "low"
		}
		if disclosure != "low" {
			out.TaskLow = ""
		}
		if disclosure != "mid" {
			out.TaskMid = ""
		}
		if disclosure != "high" {
			out.TaskHigh = ""
		}
	}
	writeJSON(w, http.StatusOK, out)
}
