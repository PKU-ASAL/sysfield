package architecture_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAssignmentsTableHasNoPhaseOrStageColumn is schema_test.go's own
// existence: docs/concepts/architecture.md D1 and 第六节 both say assignments carries
// no phase or stage column — readiness is projected from sysbox's
// conditions on every read, never stored. This test inspects
// migrations/001_init.sql's text directly rather than trusting any Go type
// to stay honest about it, so a future migration that adds such a column to
// assignments fails loudly here even if nothing in Go ever reads it.
func TestAssignmentsTableHasNoPhaseOrStageColumn(t *testing.T) {
	root := repositoryRoot(t)
	body := assignmentsTableBody(t, filepath.Join(root, "migrations", "001_init.sql"))

	forbidden := regexp.MustCompile(`(?i)\b(phase|stage)\b`)
	require.Falsef(t, forbidden.MatchString(body),
		"assignments table definition contains a phase/stage-like column; readiness must stay a projection, never stored:\n%s", body)
}

// assignmentsTableBody extracts the text between "CREATE TABLE assignments"
// and its closing ");" from a migration file, so the test can inspect
// exactly the column and constraint list — not the whole file, which is
// free to mention "phase" in a comment (as this one does, explaining why
// there is none).
func assignmentsTableBody(t *testing.T, migrationPath string) string {
	t.Helper()
	raw, err := os.ReadFile(migrationPath)
	require.NoError(t, err)

	sql := string(raw)
	marker := "CREATE TABLE public.assignments ("
	start := strings.Index(sql, marker)
	require.GreaterOrEqualf(t, start, 0, "%s must define CREATE TABLE assignments", migrationPath)

	rest := sql[start+len(marker):]
	end := strings.Index(rest, "\n);")
	require.GreaterOrEqualf(t, end, 0, "could not find end of CREATE TABLE assignments in %s", migrationPath)

	return rest[:end]
}
