package main

import (
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestObservationConfigIndependentStaticExpectation(t *testing.T) {
	for _, value := range []string{"true", "false"} {
		handler, e := observationConfig(value)
		require.NoError(t, e)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/observation-config", nil))
		expected := "0"
		if value == "true" {
			expected = "1"
		}
		require.Contains(t, w.Body.String(), "cyberfield_observation_expected "+expected)
	}
	_, e := observationConfig("invalid")
	require.Error(t, e)
}
