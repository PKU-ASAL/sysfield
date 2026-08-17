package httpapi_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAPIDocumentsSafeInitializationProjection(t *testing.T) {
	raw, err := os.ReadFile("../../../api/openapi.yaml")
	require.NoError(t, err)
	document := string(raw)
	require.Contains(t, document, "enum: [pending, provisioning, initializing, verifying, ready, quarantined]")
	require.Contains(t, document, "InitializationProjection:")
	require.Contains(t, document, "GeneratedValueMetadata:")
	require.NotContains(t, document, "secret_ref")
	require.NotContains(t, document, "plaintext")
}
