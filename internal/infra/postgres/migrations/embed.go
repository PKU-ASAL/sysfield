package migrations

import _ "embed"

// Initial is the single-baseline CyberField database schema. Every table is
// created once in its final shape; there is no incremental migration history.
//
//go:embed 001_init.sql
var Initial string
