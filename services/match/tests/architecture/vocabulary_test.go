package architecture_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// runtimeVendorTerms are words of the execution runtime's own contract. They
// belong to internal/adapter/sysbox. core and app speak of a worker, a
// topology, a runtime revision and an operation reference, so that the
// runtime behind the adapter can change without its vocabulary having spread
// through the business rules.
var runtimeVendorTerms = []string{"Sysbox", "sysbox", "AgentID", "agentID"}

// TestCoreAndAppUseTheirOwnWordsForTheRuntime checks identifiers only.
// Comments may explain, and string values at a persisted-data or bundle-format
// boundary (the sysbox/ directory of a scenario bundle, a stored status) keep
// their spelling.
func TestCoreAndAppUseTheirOwnWordsForTheRuntime(t *testing.T) {
	root := repositoryRoot(t)
	checked := 0
	for _, layer := range []string{"core", "app"} {
		base := filepath.Join(root, "internal", layer)
		err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files := token.NewFileSet()
			parsed, parseErr := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if parseErr != nil {
				return parseErr
			}
			checked++
			relative, _ := filepath.Rel(root, path)
			ast.Inspect(parsed, func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if !ok {
					return true
				}
				for _, term := range runtimeVendorTerms {
					require.NotContainsf(t, identifier.Name, term,
						"%s:%d: identifier %s uses the runtime's word %q; name it for what it is to sysfield",
						relative, files.Position(identifier.Pos()).Line, identifier.Name, term)
				}
				return true
			})
			return nil
		})
		require.NoError(t, err)
	}
	require.NotZero(t, checked, "internal/core and internal/app must contain Go files")
}
