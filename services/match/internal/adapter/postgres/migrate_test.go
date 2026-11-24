package postgres

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/stretchr/testify/require"
)

// TestMigrationChecksumsArePinned needs no database: it recomputes the
// sha256 of every migration file on disk (via the embedded FS, which is a
// byte-for-byte copy of migrations/ taken at build time) and compares it
// against migrationChecksums in migrate.go. docs/concepts/architecture.md 第八节
// names this exact failure mode: a previous system pinned checksums this
// way, and editing a historical migration file made every existing database
// refuse to start. Two things must hold for that protection to actually
// work:
//
//   - editing an already-applied migration's bytes must fail this test
//     (checksum mismatch);
//   - adding a migration file without pinning its checksum must fail this
//     test too (missing map entry), so a new migration can never sneak in
//     unpinned.
func TestMigrationChecksumsArePinned(t *testing.T) {
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)

	seen := make(map[string]bool)
	sqlFiles := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		sqlFiles++

		content, err := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, err)

		sum := sha256.Sum256(content)
		actual := hex.EncodeToString(sum[:])

		pinned, ok := migrationChecksums[entry.Name()]
		require.Truef(t, ok, "migration %s has no pinned checksum in migrationChecksums — pin it before merging", entry.Name())
		require.Equalf(t, pinned, actual,
			"migration %s does not match its pinned checksum; editing an already-applied migration is forbidden — add a new migration instead", entry.Name())

		seen[entry.Name()] = true
	}
	require.NotZero(t, sqlFiles, "migrations/ must contain at least one .sql file")

	for name := range migrationChecksums {
		require.Truef(t, seen[name], "migrationChecksums pins %s, but no such migration file exists", name)
	}
}

// TestReadMigrationsAppliesInFilenameOrder guards docs/concepts/architecture.md 第六节
// 's "文件名 NNN_*.sql...迁移从第一天起只允许追加": readMigrations must return
// files sorted lexically by name, which is what makes the NNN_ prefix a
// correct ordering scheme in the first place.
func TestReadMigrationsAppliesInFilenameOrder(t *testing.T) {
	loaded, err := readMigrations()
	require.NoError(t, err)
	require.NotEmpty(t, loaded)

	for i := 1; i < len(loaded); i++ {
		require.Lessf(t, loaded[i-1].name, loaded[i].name,
			"migrations must be sorted by filename: %s did not sort before %s", loaded[i-1].name, loaded[i].name)
	}
}

func TestV2BaselineUsesInternalUserIDs(t *testing.T) {
	raw, err := migrations.FS.ReadFile("001_init.sql")
	require.NoError(t, err)
	sql := strings.ToLower(string(raw))
	for _, declaration := range []string{
		"create table public.users",
		"id uuid default gen_random_uuid() not null",
		"create table public.oidc_identities",
		"user_id uuid not null",
		"foreign key (user_id) references public.users(id)",
		"create table public.local_admin_credentials",
		"create table public.browser_sessions",
	} {
		require.Contains(t, sql, declaration)
	}
	require.NotContains(t, sql, "student_id text primary key")
}

func TestMigrationEpochRejectsLegacyInstallations(t *testing.T) {
	legacy := map[string]string{"001_init.sql": "a-legacy-checksum"}
	require.ErrorContains(t, validateMigrationEpoch(legacy), "reset")
	require.NoError(t, validateMigrationEpoch(map[string]string{}))
}

func TestUntrackedExistingSchemaRequiresReset(t *testing.T) {
	require.ErrorContains(t, validateSchemaPresence(false, true), "reset")
	require.NoError(t, validateSchemaPresence(false, false))
	require.NoError(t, validateSchemaPresence(true, true))
}
