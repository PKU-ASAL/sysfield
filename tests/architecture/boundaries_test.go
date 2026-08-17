package architecture_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const module = "github.com/pku-asal/cyberfield"

func TestCoreDomainHasNoInfrastructureDependencies(t *testing.T) {
	for path, imports := range packageImports(t, "internal/core") {
		for _, imported := range imports {
			require.Falsef(t, strings.HasPrefix(imported, module+"/"), "%s imports internal package %s", path, imported)
			require.NotContainsf(t, imported, ".", "%s imports third-party package %s", path, imported)
		}
	}
}

func TestOnlyHostAdaptersExecuteExternalCommands(t *testing.T) {
	allowed := map[string]bool{
		"internal/adapter/ansible": true,
		"internal/ingress":         true,
	}
	for path, imports := range packageImports(t, "internal") {
		if allowed[filepath.ToSlash(filepath.Dir(path))] {
			continue
		}
		require.NotContainsf(t, imports, "os/exec", "%s must use a port instead of executing host commands", path)
	}
}

func TestHTTPAPIHasNoInfrastructureAdapterDependency(t *testing.T) {
	for path, imports := range packageImports(t, "internal/api") {
		for _, imported := range imports {
			require.Falsef(t, strings.HasPrefix(imported, module+"/internal/adapter/"), "%s imports adapter %s", path, imported)
			require.Falsef(t, strings.HasPrefix(imported, module+"/internal/infra/"), "%s imports infrastructure %s", path, imported)
		}
	}
}

func packageImports(t *testing.T, relative string) map[string][]string {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))
	base := filepath.Join(root, relative)
	result := make(map[string][]string)
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		parsed, parseErr := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if parseErr != nil {
			return parseErr
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		for _, spec := range parsed.Imports {
			value, unquoteErr := strconv.Unquote(spec.Path.Value)
			if unquoteErr != nil {
				return unquoteErr
			}
			result[filepath.ToSlash(rel)] = append(result[filepath.ToSlash(rel)], value)
		}
		return nil
	})
	require.NoError(t, err)
	return result
}
