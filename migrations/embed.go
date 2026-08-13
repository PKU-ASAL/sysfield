package migrations

import _ "embed"

// Initial is the first CyberField database migration.
//
//go:embed 001_initial.sql
var Initial string

// ProviderInstanceKey adds provider-scoped stable instance identity.
//
//go:embed 002_provider_instance_key.sql
var ProviderInstanceKey string
