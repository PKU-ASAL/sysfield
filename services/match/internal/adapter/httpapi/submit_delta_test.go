package httpapi

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSubmitResultAlwaysIncludesZeroDelta(t *testing.T) {
	for _, status := range []string{"incorrect", "already_solved"} {
		raw, err := json.Marshal(submitResult{Status: status})
		require.NoError(t, err)
		var response map[string]any
		require.NoError(t, json.Unmarshal(raw, &response))
		require.Contains(t, response, "score_delta")
		require.Equal(t, float64(0), response["score_delta"])
	}
}
