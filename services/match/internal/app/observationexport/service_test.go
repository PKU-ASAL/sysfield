package observationexport

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestChunkBudgetAllowsOneLargeRecordButNeverMore(t *testing.T) {
	b := Budget{}
	require.True(t, b.Accept(9<<20))
	require.False(t, b.Accept(1))
	b = Budget{}
	require.False(t, b.Accept((64<<20)+1))
	for i := 0; i < 4096; i++ {
		require.True(t, b.Accept(1))
	}
	require.False(t, b.Accept(1))
}
