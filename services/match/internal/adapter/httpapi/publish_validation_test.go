package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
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

func TestPublishRejectsUnsafeAndDuplicatePaths(t *testing.T) {
	metadata := base64.StdEncoding.EncodeToString([]byte("task_low: task\ncontestant_view: full\ncontestant_observation: assignment\n"))
	for _, entry := range []string{`"sysbox/../escape":"eA=="`, `"sysbox/./main.hcl":"eA=="`, `"sysbox/main.hcl":"eA=="`, `"sysbox/files":"eA==","sysbox/files/asset":"eA=="`} {
		t.Run(entry, func(t *testing.T) {
			publisher := &validationPublisher{}
			body := `{"files":{"metadata.yaml":"` + metadata + `","sysbox/main.hcl":"eA==",` + entry + `}}`
			w := httptest.NewRecorder()
			(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewBufferString(body)))
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Zero(t, publisher.calls)
		})
	}
}

func TestPublishRejectsInvalidPathEncodingWithoutReplacement(t *testing.T) {
	metadata := base64.StdEncoding.EncodeToString([]byte("task_low: task\ncontestant_view: full\ncontestant_observation: assignment\n"))
	for _, path := range []string{"sysbox/" + string([]byte{0xff}) + ".txt", `sysbox/\ud800.txt`, `sysbox/\udc00.txt`} {
		publisher := &validationPublisher{}
		body := `{"files":{"metadata.yaml":"` + metadata + `","sysbox/main.hcl":"eA==","` + path + `":"eA=="}}`
		w := httptest.NewRecorder()
		(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewBufferString(body)))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Zero(t, publisher.calls)
	}
}

func TestPublishAcceptsUnicodePathsAndRejectsEscapedDuplicateKeys(t *testing.T) {
	metadata := base64.StdEncoding.EncodeToString([]byte("task_low: task\ncontestant_view: full\ncontestant_observation: assignment\n"))
	for _, tc := range []struct {
		entry  string
		status int
	}{
		{`"sysbox/\ud83d\ude00.txt":"eA=="`, 201},
		{`"sysbox/中文.txt":"eA=="`, 201},
		{`"sysbox/\u006dain.hcl":"eA=="`, 400},
	} {
		publisher := &validationPublisher{}
		body := `{"files":{"metadata.yaml":"` + metadata + `","sysbox/main.hcl":"eA==",` + tc.entry + `}}`
		w := httptest.NewRecorder()
		(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewBufferString(body)))
		require.Equal(t, tc.status, w.Code)
		if tc.status == 400 {
			require.Zero(t, publisher.calls)
		} else {
			require.Equal(t, 1, publisher.calls)
		}
	}
}
