package archivedexport

import (
	"bytes"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

type tableRows struct {
	pgx.Rows
	items    [][]byte
	position int
}

func (r *tableRows) Next() bool             { r.position++; return r.position <= len(r.items) }
func (r *tableRows) Scan(dest ...any) error { *dest[0].(*[]byte) = r.items[r.position-1]; return nil }
func (r *tableRows) Err() error             { return nil }

func TestRequiredAuditMetadataCannotExportAsSuccessfulEmptyEvidence(t *testing.T) {
	for _, count := range []int{0, 1, 2} {
		items := make([][]byte, count)
		for i := range items {
			items[i] = []byte(`{"complete_since":"2026-01-01T00:00:00Z"}`)
		}
		var out bytes.Buffer
		err := writeTableRows(&out, &tableRows{items: items}, "flag_submission_history_metadata")
		if count == 1 {
			require.NoError(t, err)
		} else {
			require.ErrorContains(t, err, "audit history metadata")
		}
	}
	var empty bytes.Buffer
	require.NoError(t, writeTableRows(&empty, &tableRows{}, "flag_submissions"))
}
