package scoring

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSubmissionCursor(t *testing.T) {
	want := SubmissionCursor{AssignmentID: "assignment", SubmittedAt: time.Now().UTC(), ID: "00000000-0000-0000-0000-000000000042"}
	value := EncodeSubmissionCursor(want)
	got, err := DecodeSubmissionCursor(value, "assignment")
	require.NoError(t, err)
	require.Equal(t, want, *got)
	for _, invalid := range []string{"invalid", strings.Repeat("x", 1025), EncodeSubmissionCursor(SubmissionCursor{AssignmentID: "assignment"}), value} {
		_, err := DecodeSubmissionCursor(invalid, "other")
		require.ErrorIs(t, err, ErrInvalidCursor)
	}
	empty, err := DecodeSubmissionCursor("", "assignment")
	require.NoError(t, err)
	require.Nil(t, empty)
	_, err = DecodeSubmissionCursor(EncodeSubmissionCursor(SubmissionCursor{AssignmentID: "assignment", SubmittedAt: want.SubmittedAt, ID: "not-a-uuid"}), "assignment")
	require.ErrorIs(t, err, ErrInvalidCursor)
}
