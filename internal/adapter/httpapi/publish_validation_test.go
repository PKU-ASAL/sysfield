package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

type validationPublisher struct{ calls int }

func (p *validationPublisher) Publish(_ context.Context, _ scenario.BundleFiles, _ map[string]string, _ []campaign.FlagSpec) (scenario.Revision, error) {
	p.calls++
	return scenario.Revision{RevisionID: "rev", Digest: "digest"}, nil
}

func TestPublishRejectsInvalidMetadataBeforeExternalIO(t *testing.T) {
	for name, raw := range map[string]string{
		"missing task_low": "name: demo", "blank task_low": "task_low: '  '",
		"empty": "", "null": "null", "sequence": "[demo]", "malformed": "name: [",
		"numeric name": "name: 123", "nested description": "description: {text: demo}",
		"task list": "task_low: [one, two]", "blank name": "name: '  '",
		"boolean difficulty": "difficulty: true", "multiple documents": "name: demo\n---\nname: other",
	} {
		t.Run(name, func(t *testing.T) {
			publisher := &validationPublisher{}
			body, err := json.Marshal(map[string]any{"files": map[string]string{
				"metadata.yaml":   base64.StdEncoding.EncodeToString([]byte(raw)),
				"sysbox/main.hcl": base64.StdEncoding.EncodeToString([]byte("topology {}")),
			}})
			require.NoError(t, err)
			w := httptest.NewRecorder()
			(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewReader(body)))
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Contains(t, w.Body.String(), "metadata.yaml")
			require.Zero(t, publisher.calls)
		})
	}
}

func TestMetadataPreservesOptionalAndExtensionFields(t *testing.T) {
	metadata, err := parseMetadata([]byte("name: demo\ndifficulty: L1\ntask_low: |\n  first\n  second\ncustom: extension\nnested: {key: value}\n"))
	require.NoError(t, err)
	require.Equal(t, "first\nsecond\n", metadata["task_low"])
	require.Equal(t, "extension", metadata["custom"])
	require.NotContains(t, metadata, "nested")
}

func TestPublishRejectsMissingVisibilityMetadata(t *testing.T) {
	publisher := &validationPublisher{}
	body, err := json.Marshal(map[string]any{"files": map[string]string{
		"sysbox/main.hcl": base64.StdEncoding.EncodeToString([]byte("topology {}")),
	}})
	require.NoError(t, err)
	w := httptest.NewRecorder()
	(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewReader(body)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Zero(t, publisher.calls)
}
