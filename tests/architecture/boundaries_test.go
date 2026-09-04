package architecture_test

import (
	"bufio"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const module = "github.com/pku-asal/cyberfield"

// forbiddenLegacyDirectories holds two kinds of entry: the flat directory names
// the domain refactor replaced, and internal/adapters — a second spelling of the
// new architecture's internal/adapter, banned before the two can coexist.
var forbiddenLegacyDirectories = []string{
	"internal/workflow",
	"internal/api",
	"internal/connection",
	"internal/profile",
	"internal/ingress",
	"internal/catalog",
	"internal/sandbox",
	"internal/initialization",
	"internal/access",
	"internal/competition",
	"internal/observation",
	"internal/scenarioverify",
	"internal/adapters",
}

var allowedDomainImports = map[string]map[string]bool{
	"scenario":          {},
	"sandbox":           {"scenario": true},
	"initialization":    {"scenario": true, "sandbox": true},
	"access":            {"sandbox": true},
	"competition":       {"sandbox": true},
	"competitionrunner": {"scenario": true, "sandbox": true, "initialization": true, "competition": true, "scenarioverify": true},
	"observation":       {"scenario": true, "sandbox": true, "competition": true},
	"scenarioverify":    {"initialization": true},
}

func TestLegacyDirectoriesAreAbsent(t *testing.T) {
	root := repositoryRoot(t)
	for _, relative := range forbiddenLegacyDirectories {
		_, err := os.Stat(filepath.Join(root, relative))
		require.ErrorIsf(t, err, fs.ErrNotExist, "%s must be removed", relative)
	}
}

func TestTargetDomainDependencies(t *testing.T) {
	for domain, allowed := range allowedDomainImports {
		for path, imports := range packageImports(t, filepath.Join("internal", "domain", domain)) {
			for _, imported := range imports {
				require.NotEqualf(t, "os/exec", imported, "%s must execute commands through an adapter", path)
				require.Falsef(t, strings.HasPrefix(imported, "github.com/jackc/pgx"), "%s imports pgx", path)
				require.Falsef(t, strings.HasPrefix(imported, "github.com/riverqueue/river"), "%s imports River", path)

				internal := internalPackage(imported)
				if internal == "" || internal == domain {
					continue
				}
				require.Truef(t, allowed[internal], "%s imports disallowed internal domain %s", path, internal)
			}
		}
	}
}

func TestHTTPTransportHasNoConcreteInfrastructureDependency(t *testing.T) {
	for path, imports := range packageImports(t, "internal/transport/httpapi") {
		for _, imported := range imports {
			for _, forbidden := range []string{
				module + "/internal/infra/postgres",
				module + "/internal/infra/river",
				module + "/internal/infra/sysbox",
				module + "/internal/infra/ansible",
				module + "/internal/infra/ingress/agent",
			} {
				require.Falsef(t, strings.HasPrefix(imported, forbidden), "%s imports concrete adapter %s", path, imported)
			}
		}
	}
}

func TestInfrastructureLibrariesStayInTheirAdapters(t *testing.T) {
	for path, imports := range packageImports(t, "internal") {
		directory := filepath.ToSlash(filepath.Dir(path))
		for _, imported := range imports {
			if strings.HasPrefix(imported, "github.com/jackc/pgx") {
				require.Truef(t, strings.HasPrefix(directory, "internal/infra/postgres") || strings.HasPrefix(directory, "internal/testkit/postgres"), "%s imports pgx", path)
			}
			if strings.HasPrefix(imported, "github.com/riverqueue/river") {
				require.Truef(t, strings.HasPrefix(directory, "internal/infra/river"), "%s imports River", path)
			}
			if imported == "os/exec" {
				allowed := strings.HasPrefix(directory, "internal/infra/ansible") || strings.HasPrefix(directory, "internal/infra/ingress/agent")
				require.Truef(t, allowed, "%s executes host commands outside an approved adapter", path)
			}
		}
	}
}

func TestIngressAgentDoesNotImportCompetition(t *testing.T) {
	for path, imports := range packageImports(t, "internal/infra/ingress/agent") {
		require.NotContainsf(t, imports, module+"/internal/domain/competition", "%s imports competition", path)
	}
}

func TestCoreImportsOnlyTheStandardLibrary(t *testing.T) {
	root := repositoryRoot(t)
	// packageImports returns an empty map for a missing directory, so deleting
	// internal/core would make this test vacuously pass without this check.
	_, err := os.Stat(filepath.Join(root, "internal", "core", "campaign"))
	require.NoError(t, err, "internal/core/campaign must exist")

	packages := packageImports(t, filepath.Join("internal", "core"))
	require.NotEmpty(t, packages, "internal/core must contain Go files with imports")

	for path, imports := range packages {
		for _, imported := range imports {
			// Standard library import paths never contain a dot in their first
			// segment; every module path does.
			first := strings.Split(imported, "/")[0]
			require.NotContainsf(t, first, ".",
				"%s imports %s; internal/core may import the standard library only", path, imported)
		}
	}
}

func TestCoreDoesNotImportAQueue(t *testing.T) {
	// The previous system advanced state through River jobs, where JobSnooze
	// decrements attempt and MaxAttempts becomes unreachable. State advances by
	// reconciliation now; queues carry side effects only, in adapter.
	for path, imports := range packageImports(t, filepath.Join("internal", "core")) {
		for _, imported := range imports {
			require.NotContainsf(t, imported, "river", "%s imports %s", path, imported)
		}
	}
}

func TestProductionGoFilesStayBelowHardLimit(t *testing.T) {
	root := repositoryRoot(t)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			if relative == "references" || relative == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		if generatedGoFile(path) {
			return nil
		}
		file, openErr := os.Open(path)
		if openErr != nil {
			return openErr
		}
		defer file.Close()

		lines := 0
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			lines++
		}
		if scanErr := scanner.Err(); scanErr != nil {
			return scanErr
		}
		limit := 700
		if strings.HasSuffix(path, "_test.go") {
			limit = 1000
		}
		require.LessOrEqualf(t, lines, limit, "%s has %d lines; files may not exceed %d", relative, lines, limit)
		return nil
	})
	require.NoError(t, err)
}

func internalPackage(imported string) string {
	prefix := module + "/internal/"
	if !strings.HasPrefix(imported, prefix) {
		return ""
	}
	remainder := strings.TrimPrefix(imported, prefix)
	parts := strings.Split(remainder, "/")
	if parts[0] == "domain" && len(parts) >= 2 {
		return parts[1]
	}
	return parts[0]
}

func generatedGoFile(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), "Code generated") && strings.Contains(string(raw), "DO NOT EDIT")
}

func packageImports(t *testing.T, relative string) map[string][]string {
	t.Helper()
	root := repositoryRoot(t)
	base := filepath.Join(root, relative)
	result := make(map[string][]string)
	if _, err := os.Stat(base); errorsIsNotExist(err) {
		return result
	}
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

func errorsIsNotExist(err error) bool {
	return err != nil && os.IsNotExist(err)
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))
}
