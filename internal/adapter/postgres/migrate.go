// Package postgres is the PostgreSQL adapter: it implements the ports
// internal/app/reconcile declares (AssignmentStore, EventAppender) using
// github.com/jackc/pgx/v5, and it owns the migration runner that keeps a
// database's schema in step with migrations/. Per docs/architecture.md
// 第五节, this is the only layer allowed to know pgx exists — internal/core
// and internal/app depend on the port interfaces, never on this package.
package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/migrations"
)

// migrationChecksums pins the sha256 of every migration file that has ever
// shipped. This is the enforcement docs/architecture.md 第八节 asks for by
// name: a previous system pinned checksums exactly this way, and editing a
// historical migration file made every existing database refuse to start.
// Here that refusal happens twice over — Migrate checks it against a live
// database below, and TestMigrationChecksumsArePinned
// (migrate_test.go) checks it with no database at all, so CI catches an
// edited migration even where Postgres never runs.
//
// Adding an entry here is the only correct way to add a migration file:
// ReadMigrations rejects any *.sql file this map does not mention, and the
// checksum test rejects any pinned entry with no matching file.
var migrationChecksums = map[string]string{
	"022_access_lease_expiry.sql":                 "bd92b87c767d5c2a02beaa39474e5cd63dd779660520fb1fad3965284a0e21a0",
	"021_remove_legacy_team_join_credentials.sql": "f75e451a0474a2b64866674859b363fb09daad6b03c6d87a0178b10609d4e2e0",
	"020_team_tokens.sql":                         "de01644bb45b775ed7d2cfd1455734777a6a14291e1199a7c940377c39625fa7",
	"020_reopen_incomplete_cleanup.sql":           "32ebbbb6b33808bd155a847748c808c0d9c0785cf40719e513bbf4c9a993a27c",
	"019_archive_cleanup.sql":                     "f6790ac92e97cc5aea88f1ee2a31f0e0dfbecf66ceb9fb2e243c76c2ad1521f9",
	"018_api_credentials.sql":                     "40da0eb4f431fde0f34aa78a46d4838ebe11efee238d583316af38d7711e23de",
	"017_admin_invites_announcements.sql":         "54c27ca73ee5fd8d6eb16e65f3b841ce4e912271a4add14248baf4abae303e07",
	"016_team_enrollment.sql":                     "78247d670e1175acaf7939b3d6d54bb8920964b05912b0a81b3fa65796cd2f9e",
	"015_remove_legacy_team_tokens.sql":           "c4d45afe402e68a23406e919e5b8e50a9c770acd511c0b52a92977df78ab324f",
	"014_scoring.sql":                             "313a41f5b762127bf6185c7b97e027d6ae0d8bb3ebe5bad87999463a105a6967",
	"013_provisioned_packages.sql":                "ecd7fc9fa9867269b2f5337361697acc4d200a788b2a201fc756eda2a4ec30b2",
	"012_persistent_access_code.sql":              "978557980667c6b13416be4054fa8712bfea5633626e3e5c01e90386db3b49de",
	"011_oauth_sessions.sql":                      "d5317b5e831c5b7ce8f0f0360b292df41907fa5c67eb29929c9d14469d1b877f",
	"001_init.sql":                                "595a20822873e6507c47b74b8e1ab4fc356b3214d3ac184f223571233444529d",
	"002_scenario_publish.sql":                    "8f2d214f0644942f398625151553eba16dad97fd03ac2ccae9827c1062e2da4d",
	"003_assignment_sysbox_fields.sql":            "2190a50aee8975c05c8b853133ca1519e4e3d7d93b4014da1a263152ef36455b",
	"004_access_lease_peer.sql":                   "c1ed4f0532e8a94438e6c96f4832bf888a0b7fb3cefc211a5bd49790f79f1dd9",
	"005_campaign_disclosure.sql":                 "73712f10c6d416e3f7137e1f044963ebca524831fd16598d63da3b15f843ffcd",
	"006_assignment_subnets.sql":                  "72d88573839c1b9816fb2da1478d905efd1f83b42cd68b38d97eacc610f0ddc5",
	"007_campaign_max_teams.sql":                  "8d3008f6b14b86a991cb79c745394f522f8008fcca67c74fde97f3e34aeae183",
	"009_active_assignment.sql":                   "ae082888a53b8dacb90a83de2adcceb1c54e59ea4bc3d8fbd4b0e5157485774c",
	"010_auth_access.sql":                         "eee5ebc70193dc81cb2fd9db5a4225f804fa3360f6059e15ad02d00bb36c6246",
}

// migration is one file from migrations/, verified against
// migrationChecksums.
type migration struct {
	name    string
	content []byte
}

// readMigrations loads every *.sql file embedded in migrations.FS, verifies
// each against its pinned checksum, and returns them sorted by filename —
// migrations are applied "in filename order" (docs/architecture.md 第六节),
// which the NNN_ prefix makes a plain lexical sort.
func readMigrations() ([]migration, error) {
	entries, err := migrations.FS.ReadDir(".")
	if err != nil {
		return nil, fmt.Errorf("postgres: read migrations directory: %w", err)
	}

	var out []migration
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		content, err := migrations.FS.ReadFile(entry.Name())
		if err != nil {
			return nil, fmt.Errorf("postgres: read migration %s: %w", entry.Name(), err)
		}

		pinned, ok := migrationChecksums[entry.Name()]
		if !ok {
			return nil, fmt.Errorf("postgres: migration %s has no pinned checksum in migrationChecksums", entry.Name())
		}
		sum := sha256.Sum256(content)
		actual := hex.EncodeToString(sum[:])
		if actual != pinned {
			return nil, fmt.Errorf(
				"postgres: migration %s does not match its pinned checksum (pinned %s, on-disk %s) — "+
					"editing an already-applied migration is not allowed; add a new migration instead",
				entry.Name(), pinned, actual)
		}

		out = append(out, migration{name: entry.Name(), content: content})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// Migrate applies every migration not yet recorded in schema_migrations, in
// filename order, each inside its own transaction. It is safe to call on
// every process start: an already-applied migration is skipped, and a
// tampered one — pinned checksum no longer matching the file's bytes —
// fails loudly instead of running against a database that has already seen
// a different version of it.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	pending, err := readMigrations()
	if err != nil {
		return err
	}

	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			name        TEXT PRIMARY KEY,
			checksum    TEXT NOT NULL,
			applied_at  TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("postgres: create schema_migrations: %w", err)
	}

	for _, m := range pending {
		if err := applyOne(ctx, pool, m); err != nil {
			return err
		}
	}
	return nil
}

func applyOne(ctx context.Context, pool *pgxpool.Pool, m migration) error {
	sum := sha256.Sum256(m.content)
	checksum := hex.EncodeToString(sum[:])

	var alreadyApplied bool
	err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name = $1)`, m.name).Scan(&alreadyApplied)
	if err != nil {
		return fmt.Errorf("postgres: check migration %s: %w", m.name, err)
	}
	if alreadyApplied {
		return nil
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin migration %s: %w", m.name, err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after a committed tx is a documented no-op

	if _, err := tx.Exec(ctx, string(m.content)); err != nil {
		return fmt.Errorf("postgres: apply migration %s: %w", m.name, err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO schema_migrations (name, checksum) VALUES ($1, $2)`, m.name, checksum); err != nil {
		return fmt.Errorf("postgres: record migration %s: %w", m.name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit migration %s: %w", m.name, err)
	}
	return nil
}
