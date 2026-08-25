package postgres

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListActiveAccessLeasesUsesKeysetPagination(t *testing.T) {
	query := strings.Join(strings.Fields(listActiveAccessLeasesQuery), " ")

	require.Contains(t, query, "WHERE state='active' AND expires_at > now() AND id > $1")
	require.Contains(t, query, "ORDER BY id LIMIT $2")
}

func TestListExpiredAccessLeasesUsesExpiryAndIDKeysetPagination(t *testing.T) {
	query := strings.Join(strings.Fields(listExpiredAccessLeasesQuery), " ")

	require.Contains(t, query, "expires_at <= $1")
	require.Contains(t, query, "state IN ('requested','configuring','active','revoking','failed')")
	require.Contains(t, query, "AND (expires_at,id) > ($2,$3)")
	require.Contains(t, query, "ORDER BY expires_at,id LIMIT $4")
}
