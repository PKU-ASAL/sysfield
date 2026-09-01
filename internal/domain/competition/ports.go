package competition

import (
	"context"
	"encoding/json"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

var ErrVersionConflict = sandbox.ErrConflict

type CompetitionRepository interface {
	CreateTeam(context.Context, Team) error
	GetTeamByTokenHash(context.Context, []byte) (Team, error)
	UpdateTeamTokenHash(context.Context, string, []byte) error
	CreateChallenge(context.Context, Challenge) error
	CreateAssignment(context.Context, Assignment) error
	GetAssignment(context.Context, string) (Assignment, error)
	ListAssignments(context.Context) ([]Assignment, error)
	ListAssignmentsByCompetition(context.Context, string) ([]Assignment, error)
	AppendAuditEvent(context.Context, string, string, string, string, string) error
}

// SubmissionStore owns the atomic, assignment-scoped canary verification
// operation. Implementations must persist only the result, never Candidate.
type SubmissionStore interface {
	SubmitCanary(context.Context, CanarySubmission) (Submission, error)
}

// ObservationRegistrar registers an assignment's observation sources. It is a
// consumer-owned port so the competition use case stays independent of how the
// observation sources are derived or persisted.
type ObservationRegistrar interface {
	RegisterAssignmentSources(context.Context, Assignment) error
}

type CompetitionLifecycleStore interface {
	CompetitionRepository
	CreateCompetition(context.Context, Competition) error
	GetCompetition(context.Context, string) (Competition, error)
	ListCompetitions(context.Context) ([]Competition, error)
	UpdateCompetition(context.Context, Competition, int64) error
	AddTeamToCompetition(context.Context, string, string) error
	AddChallengeToCompetition(context.Context, string, string) error
	ListCompetitionTeams(context.Context, string) ([]Team, error)
	ListCompetitionChallenges(context.Context, string) ([]Challenge, error)
	SavePreflight(context.Context, string, PreflightReport) error
	GetPreflight(context.Context, string, string, int64) (PreflightReport, error)
	BeginCompetitionPreparation(context.Context, Competition, Preparation, []Team, []Challenge, int64) error
	GetPreparation(context.Context, string) (Preparation, error)
	GetPreparationByCompetition(context.Context, string) (Preparation, error)
	UpdatePreparation(context.Context, Preparation, int64) error
	ListPreparationItems(context.Context, string) ([]PreparationItem, error)
	UpdatePreparationItem(context.Context, PreparationItem, int64) error
	AllocatePreparationReplacement(context.Context, PreparationItem, int64) (PreparationItem, error)
	CommitPreparationReady(context.Context, Preparation, Competition, int64) error
	BeginPreparationAbort(context.Context, AbortPreparationCommand) (AbortPreparationResult, error)
	RetryPreparationAbort(context.Context, RetryPreparationAbortCommand) (AbortPreparationResult, error)
}

type IdempotencyStore interface {
	GetCompetitionCommand(context.Context, string, string, string) (json.RawMessage, bool, error)
	SaveCompetitionCommand(context.Context, string, string, string, json.RawMessage) error
}

// The following are narrow, consumer-owned capabilities that the competition
// service asserts on its store. Each is named so the adapter's `var _`
// assertion checks the contract at compile time, instead of a runtime type
// assertion silently degrading to ErrInvalidCompetitionResource (which the HTTP
// layer turns into a 500). ListAssignmentsByCompetition is intentionally absent:
// it is already part of CompetitionRepository, so the service calls it directly.

type PreparationAbortQueryStore interface {
	GetPreparationAbortOperation(context.Context, string) (PreparationAbortOperation, error)
	ListPreparationCleanupTargets(context.Context, string) ([]PreparationCleanupTarget, error)
}

type PreparationReplacementRequester interface {
	RequestPreparationReplacement(context.Context, string, string, string) error
}

type CompetitionEndStore interface {
	EndCompetitionWithAccessRevokes(context.Context, string, int64) (Competition, error)
}

type AsyncAccessRevoker interface {
	RevokeSandboxAccessAsync(context.Context, string, int64) error
}

type SandboxLookup interface {
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
}

type CompetitionSandboxIDLister interface {
	ListCompetitionSandboxIDs(context.Context, string) ([]string, error)
}

type CompetitionGeneratedValueIDLister interface {
	ListCompetitionGeneratedValueIDs(context.Context, string) ([]string, error)
}

type CompetitionArchiver interface {
	ArchiveCompetitionWithMetadata(context.Context, string, int64, time.Time) (Competition, error)
}

type CompetitionSandboxDestroyedChecker interface {
	CompetitionSandboxesDestroyed(context.Context, string) (bool, error)
}

type PreflightReport struct {
	ID            string           `json:"id"`
	FrozenVersion int64            `json:"frozen_version"`
	Checks        []PreflightCheck `json:"checks"`
	CreatedAt     time.Time        `json:"created_at"`
}

type PreflightCheck struct {
	Name        string `json:"name"`
	State       string `json:"state"`
	Class       string `json:"class,omitempty"`
	ChallengeID string `json:"challenge_id,omitempty"`
	Action      string `json:"action,omitempty"`
}

func (r PreflightReport) Passed() bool {
	if r.ID == "" || r.FrozenVersion < 1 || len(r.Checks) == 0 {
		return false
	}
	for _, check := range r.Checks {
		if check.State != "passed" {
			return false
		}
	}
	return true
}
