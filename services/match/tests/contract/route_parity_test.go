package contract_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func contractedHTTPPath(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/auth/") || path == "/health" || path == "/ready"
}

func routeOperations(filename string, source any) (map[string]bool, error) {
	f, err := parser.ParseFile(token.NewFileSet(), filename, source, 0)
	if err != nil {
		return nil, err
	}
	operations := map[string]bool{}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (selector.Sel.Name != "HandleFunc" && selector.Sel.Name != "Handle") {
			return true
		}
		if len(call.Args) == 0 {
			err = fmt.Errorf("%s: route registration without pattern", filename)
			return true
		}
		literal, ok := call.Args[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			err = fmt.Errorf("%s: route pattern must be a string literal", filename)
			return true
		}
		pattern, unquoteErr := strconv.Unquote(literal.Value)
		if unquoteErr != nil {
			err = unquoteErr
			return true
		}
		method, path, hasMethod := strings.Cut(pattern, " ")
		if !hasMethod {
			path = pattern
		}
		// The public mux mounts the authenticated API mux at this prefix.
		if selector.Sel.Name == "Handle" && pattern == "/v1/" {
			return true
		}
		if contractedHTTPPath(path) {
			if !hasMethod {
				err = fmt.Errorf("%s: API route requires an explicit method: %s", filename, pattern)
				return true
			}
			operations[method+" "+path] = true
		}
		return true
	})
	return operations, err
}

func TestHTTPRouteScanner(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
		invalid    bool
	}{
		{"literal", `mux.HandleFunc("GET /v1/things", handler)`, []string{"GET /v1/things"}, false},
		{"conditional", `if enabled { mux.HandleFunc("GET /v1/things", handler) }`, []string{"GET /v1/things"}, false},
		{"auth endpoint", `mux.HandleFunc("POST /auth/select", handler)`, []string{"POST /auth/select"}, false},
		{"health endpoint", `mux.HandleFunc("GET /health", handler)`, []string{"GET /health"}, false},
		{"other endpoints", `mux.HandleFunc("GET /internal/status", handler)`, nil, false},
		{"dynamic", `mux.HandleFunc(pattern, handler)`, nil, true},
		{"methodless", `mux.HandleFunc("/v1/things", handler)`, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := routeOperations("fixture.go", "package fixture; func register(){"+tc.body+"}")
			if tc.invalid {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, got, len(tc.want))
			for _, op := range tc.want {
				require.True(t, got[op])
			}
		})
	}
}

func operationDifference(left, right map[string]bool) []string {
	var missing []string
	for operation := range left {
		if !right[operation] {
			missing = append(missing, operation)
		}
	}
	sort.Strings(missing)
	return missing
}

func TestHTTPRouteContractParity(t *testing.T) {
	// loadsysfieldContract resolves paths from the test source location too.
	directory := filepath.Join("..", "..", "internal", "adapter", "httpapi")
	entries, err := os.ReadDir(directory)
	require.NoError(t, err)
	registered := map[string]bool{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		operations, err := routeOperations(filepath.Join(directory, entry.Name()), nil)
		require.NoError(t, err)
		for operation := range operations {
			registered[operation] = true
		}
	}
	gateway, err := routeOperations(filepath.Join("..", "..", "cmd", "sysfield-gateway", "handler.go"), nil)
	require.NoError(t, err)
	for operation := range gateway {
		registered[operation] = true
	}
	require.NotEmpty(t, registered)
	paths := loadsysfieldContract(t)["paths"].(map[string]any)
	declared := map[string]bool{}
	for path, raw := range paths {
		if !contractedHTTPPath(path) {
			continue
		}
		for method := range raw.(map[string]any) {
			if strings.Contains(" get post put patch delete head options trace ", " "+method+" ") {
				declared[strings.ToUpper(method)+" "+path] = true
			}
		}
	}
	require.Empty(t, operationDifference(registered, declared), "registered operations missing from OpenAPI")
	require.Empty(t, operationDifference(declared, registered), "stale OpenAPI operations without HTTP routes")
}

func TestHTTPRouteDifferencesAreBidirectional(t *testing.T) {
	registered := map[string]bool{"GET /v1/current": true, "POST /v1/new": true}
	declared := map[string]bool{"GET /v1/current": true, "DELETE /v1/stale": true}
	require.Equal(t, []string{"POST /v1/new"}, operationDifference(registered, declared))
	require.Equal(t, []string{"DELETE /v1/stale"}, operationDifference(declared, registered))
}

func TestResourceAndAnnouncementContractsPreserveWireFields(t *testing.T) {
	document := loadsysfieldContract(t)
	for schemaName, fields := range map[string][]string{
		"AssignmentResources": {"assignment_id", "topology_name", "nodes"},
		"AssignmentResource":  {"resource", "name", "provider", "external_id", "status", "health", "addresses"},
		"Announcement":        {"id", "campaign_id", "title", "content", "pinned", "archived_at"},
		"ImportTeamsResult":   {"campaign_id", "imported", "total", "failures", "invitations"},
		"UsageHistory":        {"step_seconds", "points", "contributors"},
	} {
		properties := sysfieldSchema(t, document, schemaName)["properties"].(map[string]any)
		for _, field := range fields {
			require.Contains(t, properties, field, schemaName)
		}
	}
	point := sysfieldSchema(t, document, "UsagePoint")["properties"].(map[string]any)
	for _, name := range []string{"cpu", "memory", "nodes", "environments", "coverage"} {
		require.Equal(t, true, point[name].(map[string]any)["nullable"], "missing samples must not become zero")
	}
	var visit func(any)
	visit = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			if r, ok := v["$ref"].(string); ok && strings.HasPrefix(r, "#/") {
				var target any = document
				for _, part := range strings.Split(strings.TrimPrefix(r, "#/"), "/") {
					object, ok := target.(map[string]any)
					require.True(t, ok, "invalid reference %s", r)
					target, ok = object[part]
					require.True(t, ok, "unresolved reference %s", r)
				}
			}
			for _, child := range v {
				visit(child)
			}
		case []any:
			for _, child := range v {
				visit(child)
			}
		}
	}
	visit(document)
}
