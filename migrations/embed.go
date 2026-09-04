// Package migrations embeds the SQL migration files so a single compiled
// binary carries them without depending on any filesystem layout at
// runtime. It contains no logic of its own — applying migrations, tracking
// which have run, and pinning their checksums all live in
// internal/adapter/postgres, the only package that talks to a real
// database.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS
