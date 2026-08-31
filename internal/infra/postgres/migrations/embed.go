package migrations

import _ "embed"

//go:embed 001_init.sql
var Initial string

// AddCompetitionKind adds the competition kind column (competition|trial).
//
//go:embed 002_add_competition_kind.sql
var AddCompetitionKind string
