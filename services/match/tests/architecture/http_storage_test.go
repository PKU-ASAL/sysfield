package architecture_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHTTPDoesNotImportPostgres(t *testing.T) {
	imports := packageImports(t, filepath.Join("internal", "adapter", "httpapi"))
	require.NotEmpty(t, imports)
	const postgres = "github.com/pku-asal/cyberfield/internal/adapter/postgres"
	for path, dependencies := range imports {
		for _, dependency := range dependencies {
			require.Falsef(t, dependency == postgres || strings.HasPrefix(dependency, postgres+"/"), "%s imports %s; HTTP must consume application contracts, not PostgreSQL types", path, dependency)
		}
	}
}
