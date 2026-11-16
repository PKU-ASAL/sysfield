// Package assignmentquery defines application contracts shared by protocol and persistence adapters.
package assignmentquery

import (
	"context"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

// Assignment is the read model. TopologyName is derived by consumers from the
// campaign/team/revision/generation, matching the reconciler.
type Assignment struct {
	Release    release.Decision
	Assignment campaign.Assignment
	Version    int64
	// DisplayName and Ordinal are the assignment's scenario identity within its
	// campaign. They are populated only by ListAssignmentsForTeam (the
	// contestant overview); the operator's ListAssignments and the single-row
	// reads leave them zero-valued. A contestant uses them to know which problem
	// an assignment is and in what order to solve them.
	MatchID     string
	RedTeamName string
	DisplayName string
	Ordinal     int
}

// Event is an immutable timeline entry. Conditions is normalized to an empty
// slice by readers when no snapshot exists; Observed preserves that distinction.
type Event struct {
	OccurredAt time.Time
	Actor      string
	FromPhase  string
	ToPhase    string
	Reason     string
	Message    string
	Observed   bool
	Conditions []campaign.Condition
}

// Observation carries bounded metadata and an external sensor reference.
type Observation struct {
	Source      string
	ExternalRef string
	OccurredAt  time.Time
	Metadata    map[string]any
}

// Reader exposes assignment projections and never mutates lifecycle state.
type Reader interface {
	ListAssignments(context.Context, string) ([]Assignment, error)
	GetAssignment(context.Context, string) (Assignment, error)
	ListAssignmentsForTeam(context.Context, string, string) ([]Assignment, error)
	GetAssignmentByTriple(context.Context, string, string, string) (Assignment, error)
	ListEvents(context.Context, string) ([]Event, error)
	ListObservations(context.Context, string) ([]Observation, error)
	ListCanaryCandidates(context.Context) ([]canary.Candidate, error)
}
