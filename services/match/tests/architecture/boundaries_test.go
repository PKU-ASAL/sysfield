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

// forbiddenLegacyDirectories names directories that must never exist again.
//
// Three kinds of entry:
//   - internal/domain, internal/infra, internal/transport, internal/platform,
//     internal/testkit — the architecture deleted in the rewrite. Their return
//     would mean the three-layer core/app/adapter split was abandoned.
//   - the flat names an earlier domain refactor had already replaced.
//   - internal/adapters — a second spelling of internal/adapter, banned before
//     the two can coexist.
var forbiddenLegacyDirectories = []string{
	"internal/domain",
	"internal/infra",
	"internal/transport",
	"internal/platform",
	"internal/testkit",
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

func TestLegacyDirectoriesAreAbsent(t *testing.T) {
	root := repositoryRoot(t)
	for _, relative := range forbiddenLegacyDirectories {
		_, err := os.Stat(filepath.Join(root, relative))
		require.ErrorIsf(t, err, fs.ErrNotExist, "%s must be removed", relative)
	}
}

// TestCoreImportsOnlyTheStandardLibrary is the load-bearing constraint of the
// whole layering. The design's correctness rests on Decide being a pure
// function; the first database or HTTP import into internal/core would quietly
// turn the kernel into another coupled layer.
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

// TestAppImportsOnlyCoreAndTheStandardLibrary guards the app layer's one-line
// judgment from docs/concepts/architecture.md 第五节: app 知道「要做什么」，不知道
// 「怎么发出去」——it may depend on the core kernel's decisions and the
// standard library, but never on a concrete adapter, DB driver, HTTP
// library, or queue. Those belong in internal/adapter, wired in behind the
// port interfaces app declares.
func TestAppImportsOnlyCoreAndTheStandardLibrary(t *testing.T) {
	root := repositoryRoot(t)
	// packageImports returns an empty map for a missing directory, so deleting
	// internal/app would make this test vacuously pass without this check.
	_, err := os.Stat(filepath.Join(root, "internal", "app"))
	require.NoError(t, err, "internal/app must exist")

	packages := packageImports(t, filepath.Join("internal", "app"))
	require.NotEmpty(t, packages, "internal/app must contain Go files with imports")

	const coreModulePrefix = "git.pku.edu.cn/oslab/sysfield/services/match/internal/core"
	for path, imports := range packages {
		for _, imported := range imports {
			// The shared pure authorization policy is the sole allowed application dependency.
			if imported == "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization" || imported == "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination" || imported == coreModulePrefix || strings.HasPrefix(imported, coreModulePrefix+"/") {
				continue
			}
			// Standard library import paths never contain a dot in their first
			// segment; every module path does.
			first := strings.Split(imported, "/")[0]
			require.NotContainsf(t, first, ".",
				"%s imports %s; internal/app may import core, shared authorization policy and the standard library only", path, imported)
		}
	}
}

// TestCoreDoesNotImportAQueue guards a specific past failure: the previous
// system advanced state through River jobs, where JobSnooze decrements attempt
// and MaxAttempts becomes unreachable, so a stuck job could retry forever.
// State advances by reconciliation now; queues carry side effects only, in
// adapter.
func TestCoreDoesNotImportAQueue(t *testing.T) {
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
			// Runtime data and local tooling state live alongside the source but
			// are not production Go code; skip them so root-owned session files
			// (which a container writes and later chowns) cannot break the walk.
			switch entry.Name() {
			case ".git", ".sysfield", ".sysbox", ".tmp", ".claude", ".superpowers", "node_modules", "__pycache__":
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

// TestCoreAndAppDoNotImportAdapter guards docs/concepts/architecture.md 第五节's
// dependency direction: adapter knows protocol details and depends inward on
// app and core, never the other way around. internal/core and internal/app
// each have their own "imports only X" test above; this one is the
// complementary check now that internal/adapter exists — a stray import in
// either direction back into it would let a concrete driver (pgx, an HTTP
// client, ...) leak into a layer that is supposed to know nothing about how
// its ports are actually implemented.
func TestCoreAndAppDoNotImportAdapter(t *testing.T) {
	root := repositoryRoot(t)
	_, err := os.Stat(filepath.Join(root, "internal", "adapter"))
	require.NoError(t, err, "internal/adapter must exist")

	const adapterModulePrefix = "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter"
	for _, relative := range []string{filepath.Join("internal", "core"), filepath.Join("internal", "app")} {
		packages := packageImports(t, relative)
		require.NotEmptyf(t, packages, "%s must contain Go files with imports", relative)
		for path, imports := range packages {
			for _, imported := range imports {
				require.NotContainsf(t, imported, adapterModulePrefix,
					"%s imports %s; dependencies point inward only — internal/core and internal/app may not import internal/adapter", path, imported)
			}
		}
	}
}

// TestWireGuardDataplaneHasNoCompetitionVocabulary guards the data plane's
// "does not know about competition" boundary (docs/design/access-dataplane.md):
// sysfield-access answers only key/peer/info and must never mention campaign,
// assignment, team, scenario, canary, or any competition vocabulary. A stray
// word would mean the privileged data plane started knowing about the
// competition domain — exactly the coupling the architecture forbids.
func TestWireGuardDataplaneHasNoCompetitionVocabulary(t *testing.T) {
	root := repositoryRoot(t)
	base := filepath.Join(root, "cmd", "sysfield-access")
	_, err := os.Stat(base)
	require.NoError(t, err, "cmd/sysfield-access must exist")

	forbidden := []string{"campaign", "assignment", "team", "scenario", "canary", "比赛", "队伍", "赛题", "参赛"}
	err = filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		lower := strings.ToLower(string(raw))
		for _, word := range forbidden {
			require.NotContainsf(t, lower, word,
				"%s contains %q; sysfield-access must not know about the competition domain", path, word)
		}
		return nil
	})
	require.NoError(t, err)
}

func generatedGoFile(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), "Code generated") && strings.Contains(string(raw), "DO NOT EDIT")
}

// packageImports maps each non-test Go file under relative to its imports.
//
// It returns an empty map when the directory does not exist, so any caller
// asserting a constraint over a directory must separately assert that the
// directory is there. Otherwise deleting the code makes the constraint pass.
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

// prepare.py copies these packages into the pinned Tetragon module. Business
// application dependencies cannot be rewritten into that standalone build.
func TestSensorSourcePackagesDoNotImportApplication(t *testing.T) {
	for _, directory := range []string{"observationarchive", "observationsource"} {
		for path, imports := range packageImports(t, filepath.Join("internal", "adapter", directory)) {
			for _, imported := range imports {
				require.Falsef(t, strings.Contains(imported, "/internal/app/"), "sensor package %s imports application package %s", path, imported)
			}
		}
	}
}
