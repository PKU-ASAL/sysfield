// Package postgres is the PostgreSQL adapter: it implements the ports
// internal/app/reconcile declares (AssignmentStore, EventAppender) using
// github.com/jackc/pgx/v5, and it owns the migration runner that keeps a
// database's schema in step with migrations/. Per docs/concepts/architecture.md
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

	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
)

// migrationChecksums pins the sha256 of every migration file that has ever
// shipped. This is the enforcement docs/concepts/architecture.md 第八节 asks for by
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
	"045_credential_parent.sql":             "cc5e2192cc64653af665d67571a477c48d5a361c93210cf46b13f81db4df9b29",
	"044_worker_blackbox.sql":               "0dfea64007fd51660985e189c73c20f874fe5625d7acb426eeba8c894aad76ce",
	"043_residue.sql":                       "14e91c9cf2707d3de27dda022b675a24585dbf7132811ad88d816bbd86eeb7c2",
	"042_workers.sql":                       "91c98b0f6bc572b11e843ca1896d5a3cd34eaca87033ed48325b203068563a8f",
	"041_reset_placement_hint.sql":          "b3880893b1b0b262c715cc5a3be744f5e27daa2a9ef34752b38277bea351f96b",
	"040_reset_abandon.sql":                 "33092e0f2d5e48fdc07387c537811f67405e37d9feb4f5f36255397fe33ef597",
	"036_objective_adjustments.sql":         "2f4b2262d885d6f91df68eeca32e5624d9a3a35576781b64420ddd850a228d76",
	"037_runtime_placements.sql":            "ad9c1a2caa509ec3179117146e17b8e793e084310b6cf8d06e1e51e694f16bde",
	"038_release_retries.sql":               "7e412f63df0ba234a1beb26229da1b7791ad87c81e4e5efc449c7c0e2c5d9582",
	"039_runtime_error_class.sql":           "76f83675b6f3f85218f66137a3ca17bd5912da110250323749b1c5eeb8283412",
	"035_adjusted_scores.sql":               "7a34ce8464cbe65673b48ec3b9b8a87765391e62b847d33cd8ae598b91fba9e9",
	"034_service_credential_audit.sql":      "175ea7cbab738df28727d67bc120773c371fd3378538ee8c403ca4e6003e67d6",
	"033_locked_flag_scoring.sql":           "83f3bc755f525c5c849f3c28e425eaa14571d5ca01054a3f67c334e7c9cf7d44",
	"032_topology_gateway_placement.sql":    "d7b1ebd8332278cc6e05abd2bef6886ab24f9e0df3aa3e75201a8cecef696c78",
	"031_team_name_history.sql":             "c9ff7a4b054f117acbfb060ba85c2d5f8a165df4d5da04d491f3366dd6a13ac6",
	"030_submission_audit.sql":              "507ac0657ce41d854ad7b44f84da6bc784318ae1c77b9051e5587ecaba882551",
	"029_unified_browser_auth.sql":          "608df50467ed7e9d21f9a5fc5fefa9780356c0651bb995a57eb64eb7b84e968e",
	"028_scenario_release.sql":              "7e8a4f885ec799a8029f0094efbc3f87af7874df6b60732e01f51729ed9ee901",
	"026_admin_environment_control.sql":     "d7d10e243549e2e421bff0c235a2026fbb31f0313c38401dc7fbc02a0bdedef8",
	"025_campaign_scenario_changes.sql":     "3f287a076332242880ffdfd4343615da21fcaf545486a629c243a622d1816e9b",
	"024_observation_compression.sql":       "946261e7acf394aa5c459c05ce0dd7021907803ea1350116df44a1982c5ed682",
	"023_observation_retention.sql":         "5a025ee7d8f975a450732b3df8af1dde4d18579a2139ff45982851ef64fe8ba8",
	"022_local_registration.sql":            "ebfd0eb843c40dec3302671bcead07d383805b44c8fb07bed5f68779bea9f361",
	"021_archived_exports.sql":              "94d90fb9c27351ebbdb3c701d994e5c0c5f13fdda02dcb21f8ef1107a780af57",
	"020_user_approval.sql":                 "949d30541f8db3ede861956ecbaea774224bfbc6787b11a41070bfe8a171ed81",
	"019_match_aggregate.sql":               "bb0ea9017163569bbe8234f457317415ab9711bd00f4316d5a4f4b063ebd0136",
	"018_legacy_match_membership.sql":       "744795dc640fc664f165bce90304f8a3552edf7ef8027dacf0be09c2347d3efa",
	"017_match_aggregate_cleanup.sql":       "f5564c847c1f2ba2b5abb9e83d3590ad501d7094f3d97e40550d27f12e66d5b4",
	"016_match_pairing.sql":                 "50f231d12942f42adae6fa4b1ea008f19c4d2b6a955f61c24c9eb018705899d5",
	"015_match_groups.sql":                  "40b97426526bd497871cb916d3e7999f06a4a4dc347eac4ae053de809ed6706e",
	"014_reset_approval.sql":                "c0b0c2b7560e4ca226774fdcf5833f761c2d2769a95dcc8cbc96e3972a1147f7",
	"013_reset_policy.sql":                  "2a47b5dc77dfdf4cda42ec89581c51fbbb1fdf4d91919221affa70774bc64860",
	"012_reset_requests.sql":                "ca301056287af5048eb32c3dcc3118437328ea4b9cf5f62fbe552361ef43411d",
	"011_red_seat_awards.sql":               "88a90abf8daae16c80e0c6f9668dec7c3c9c760384d3efeccf0a876c0c9f354d",
	"010_matches_and_seats.sql":             "1412218313e3fa68520ce0265053f7480009d675e89c4eef61828550cfec29f5",
	"009_generation_flag_instances.sql":     "386184a207dd4f6360d83f803e9c6027a7e775931a625272bc1669d5989021bf",
	"008_apply_runtime_operations.sql":      "b8e10f1cf1c70f6941f512a9824bcf7a53c45859961c0f6154e8221abce1fd5d",
	"003_access_addresses.sql":              "4942e1851f19cd4097898444e020c69e77184cdcd5d1a74238a45755a5877acf",
	"004_observation_references.sql":        "9863f31100aa9124f316c509eb72232c0150965172b5ce0ec5a4a31334e3d210",
	"005_assignment_suspend.sql":            "0e7c276ea70a2f2248be2139ffd828677da1ac79fcd8ad4772f7d2bb940b28b2",
	"007_assignment_runtime_operations.sql": "f439bc33c11d8b24a71a7c33e5c4fb0bdbd62765b9b63a86618100e6afed72fb",
	"001_init.sql":                          "6eb1244c57ec24e37d4a511c8e9fa3297edd5abb76ec8341cbd2df2ad909b187",
	"002_resource_identifiers.sql":          "efd8ce8c42d4ee1b625ed1e138b39effdeccb7759a50cb82630c4a91fd95d884",
	"006_assignment_intent.sql":             "dbe68f7d84d17ffe224e9651a018c2baf56aae7078ff81b8e47216fbf79caccb",
}

// migration is one file from migrations/, verified against
// migrationChecksums.
type migration struct {
	name    string
	content []byte
}

// readMigrations loads every *.sql file embedded in migrations.FS, verifies
// each against its pinned checksum, and returns them sorted by filename —
// migrations are applied "in filename order" (docs/concepts/architecture.md 第六节),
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
	var hasMigrationTable, hasUsersTable bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('public.schema_migrations') IS NOT NULL, to_regclass('public.users') IS NOT NULL`).Scan(&hasMigrationTable, &hasUsersTable); err != nil {
		return fmt.Errorf("postgres: inspect schema epoch: %w", err)
	}
	if err := validateSchemaPresence(hasMigrationTable, hasUsersTable); err != nil {
		return err
	}

	if _, err := pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS public.schema_migrations (
			name        TEXT PRIMARY KEY,
			checksum    TEXT NOT NULL,
			applied_at  TIMESTAMPTZ NOT NULL DEFAULT now()
		)
	`); err != nil {
		return fmt.Errorf("postgres: create schema_migrations: %w", err)
	}
	rows, err := pool.Query(ctx, `SELECT name, checksum FROM public.schema_migrations`)
	if err != nil {
		return fmt.Errorf("postgres: read migration epoch: %w", err)
	}
	applied := make(map[string]string)
	for rows.Next() {
		var name, checksum string
		if err := rows.Scan(&name, &checksum); err != nil {
			rows.Close()
			return fmt.Errorf("postgres: read migration epoch: %w", err)
		}
		applied[name] = checksum
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("postgres: read migration epoch: %w", err)
	}
	if err := validateMigrationEpoch(applied); err != nil {
		return err
	}

	for _, m := range pending {
		if err := applyOne(ctx, pool, m); err != nil {
			return err
		}
	}
	return nil
}

func validateSchemaPresence(hasMigrationTable, hasUsersTable bool) error {
	if !hasMigrationTable && hasUsersTable {
		return fmt.Errorf("postgres: untracked existing schema; back up and reset before installing identity v2")
	}
	return nil
}

func validateMigrationEpoch(applied map[string]string) error {
	if len(applied) == 0 {
		return nil
	}
	if applied["001_init.sql"] != migrationChecksums["001_init.sql"] {
		return fmt.Errorf("postgres: unsupported database schema; back up and reset before installing identity v2")
	}
	for name, checksum := range applied {
		if migrationChecksums[name] != checksum {
			return fmt.Errorf("postgres: unsupported migration %s; back up and reset before installing identity v2", name)
		}
	}
	return nil
}

func applyOne(ctx context.Context, pool *pgxpool.Pool, m migration) error {
	sum := sha256.Sum256(m.content)
	checksum := hex.EncodeToString(sum[:])

	var alreadyApplied bool
	err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM public.schema_migrations WHERE name = $1)`, m.name).Scan(&alreadyApplied)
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
		`INSERT INTO public.schema_migrations (name, checksum) VALUES ($1, $2)`, m.name, checksum); err != nil {
		return fmt.Errorf("postgres: record migration %s: %w", m.name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit migration %s: %w", m.name, err)
	}
	return nil
}
