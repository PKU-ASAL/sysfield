package main

import (
	"os"
	"path/filepath"
	"strings"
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

func TestValidateRejectsMissingRequiredResponsesAndBodyLimit(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.yaml"))
	require.NoError(t, err)

	tests := []struct {
		name        string
		old         string
		new         string
		wantMessage string
	}{
		{"publish 413", "        \"413\":\n          $ref: \"#/components/responses/RequestTooLarge\"\n", "", "413"},
		{"publish 415", "        \"415\":\n          $ref: \"#/components/responses/UnsupportedMediaType\"\n", "", "415"},
		{"list 500", "        \"500\":\n          $ref: \"#/components/responses/InternalError\"\n", "", "500"},
		{"body limit", "        description: Request body is limited to 2097152 bytes (2 MiB).\n", "", "2097152 bytes"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			modified := strings.Replace(string(data), test.old, test.new, 1)
			require.NotEqual(t, string(data), modified, "fixture marker must exist")
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
			require.ErrorContains(t, validate(path), test.wantMessage)
		})
	}
}

func TestValidateRejectsMalformedStructuresWithoutPanicking(t *testing.T) {
	tests := []struct {
		name, document string
	}{
		{"scalar operation", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: broken}}\ncomponents: {schemas: {}}\n"},
		{"scalar responses", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: {responses: broken}}}\ncomponents: {schemas: {}}\n"},
		{"scalar schema", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: {responses: {}}}, '/v1/scenarios/{scenario}/revisions': {post: {responses: {}}}, '/v1/scenario-revisions/{revision}/prepare': {post: {responses: {}}}, '/v1/sandboxes': {get: {responses: {}}}, '/v1/sandboxes/{sandbox}': {get: {responses: {}}}}\ncomponents: {schemas: {Error: broken}}\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(test.document), 0o600))
			require.NotPanics(t, func() { require.Error(t, validate(path)) })
		})
	}
}
