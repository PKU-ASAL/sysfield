package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func IsolatedDSN(t *testing.T, dsn string) string {
	t.Helper()
	var raw [8]byte
	_, err := rand.Read(raw[:])
	require.NoError(t, err)
	schema := "cf_test_" + hex.EncodeToString(raw[:])
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	_, err = pool.Exec(context.Background(), `CREATE SCHEMA `+schema)
	require.NoError(t, err)
	pool.Close()
	t.Cleanup(func() {
		cleanup, openErr := pgxpool.New(context.Background(), dsn)
		if openErr == nil {
			_, _ = cleanup.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
			cleanup.Close()
		}
	})
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	return u.String()
}
