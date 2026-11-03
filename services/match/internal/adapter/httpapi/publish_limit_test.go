package httpapi

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublishBodyLimit(t *testing.T) {
	body, err := json.Marshal(map[string]any{"files": map[string]string{
		"metadata.yaml":   base64.StdEncoding.EncodeToString([]byte("task_low: demo\ncontestant_view: full\ncontestant_observation: assignment\n")),
		"sysbox/main.hcl": base64.StdEncoding.EncodeToString([]byte("topology {}")),
	}})
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		size     int
		trailing bool
		status   int
	}{
		{"exact limit", 64 << 20, false, 201},
		{"one byte over", (64 << 20) + 1, false, 413},
		{"trailing bytes count", (64 << 20) + 1, true, 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			padding := bytes.Repeat([]byte(" "), tc.size-len(body))
			var payload []byte
			if tc.trailing {
				payload = append(append([]byte{}, body...), padding...)
			} else {
				payload = append(padding, body...)
			}
			publisher := &validationPublisher{}
			w := httptest.NewRecorder()
			(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewReader(payload)))
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == 201 {
				require.Equal(t, 1, publisher.calls)
			} else {
				require.Zero(t, publisher.calls)
			}
		})
	}
}

func TestPublishRejectsTrailingJSON(t *testing.T) {
	for _, tail := range []string{`{}`, `invalid`} {
		publisher := &validationPublisher{}
		w := httptest.NewRecorder()
		(&Server{publisher: publisher}).handlePublishScenario(w, httptest.NewRequest(http.MethodPost, "/v1/scenarios", bytes.NewBufferString(`{"files":{}} `+tail)))
		require.Equal(t, http.StatusBadRequest, w.Code)
		require.Zero(t, publisher.calls)
	}
}
