package postgres_test

import (
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"github.com/stretchr/testify/require"
)

func TestLocalPasswordHashIsSaltedAndVerified(t *testing.T) {
	a, err := postgres.HashLocalPassword("a-long-local-password")
	require.NoError(t, err)
	b, err := postgres.HashLocalPassword("a-long-local-password")
	require.NoError(t, err)
	require.NotEqual(t, a, b)
	require.True(t, postgres.VerifyLocalPassword(a, "a-long-local-password"))
	require.False(t, postgres.VerifyLocalPassword(a, "wrong-password"))
	require.False(t, postgres.VerifyLocalPassword("corrupt", "a-long-local-password"))
}
