package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateAcceptsCyberFieldContract(t *testing.T) {
	require.NoError(t, validate(filepath.Join("..", "..", "api", "openapi.yaml")))
}

func TestValidateRejectsMissingRequiredPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte("openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {}\ncomponents: {schemas: {}}\n"), 0o600))
	require.ErrorContains(t, validate(path), "/v1/health")
}
