package migrations

import _ "embed"

// Initial is the first CyberField database migration.
//
//go:embed 001_initial.sql
var Initial string
