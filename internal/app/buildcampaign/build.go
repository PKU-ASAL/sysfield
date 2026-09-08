// Package buildcampaign turns a published scenario roster into a committed
// campaign: it validates the roster, resolves each scenario revision against
// the catalog, expands the team×scenario matrix into assignments, derives a
// canary for each assignment, and hands the whole thing to the store in one
// commit. It is the app-layer use case for C1
// (docs/design/agent-native-and-access.md): the "建赛" step that closes the
// gap between a published scenario and the expected state the reconciler
// converges.
package buildcampaign

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

// ErrInvalidCampaign reports a roster that cannot become a campaign: an empty
// id or name, or a missing team/scenario side of the matrix.
var ErrInvalidCampaign = errors.New("buildcampaign: invalid campaign")

// ErrScenarioNotFound reports that a roster named a scenario revision id that
// resolves to no published revision — a client mistake (404), distinct from
// the internal errors that should surface as 500.
var ErrScenarioNotFound = errors.New("buildcampaign: scenario revision not found")

// ScenarioCatalog resolves a published scenario revision id back to its
// immutable revision and the canary variable name its bundle declared.
type ScenarioCatalog interface {
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, string, error)
}

// CampaignStore commits a whole campaign atomically: campaign, team and
// scenario snapshots, assignments, and canaries. CommitCampaign must be
// idempotent — re-committing the same campaign id is not an error.
type CampaignStore interface {
	CommitCampaign(ctx context.Context, commit CampaignCommit) error
}

// TeamSnapshot is one frozen team row at commit time: the id plus the name as
// it was when the campaign committed.
type TeamSnapshot struct {
	ID   string
	Name string
}

// ScenarioSnapshot is one frozen scenario row: which published revision the
// campaign committed to and the display name to present it under.
type ScenarioSnapshot struct {
	RevisionID  string
	DisplayName string
}

// AssignmentCommit pairs one assignment's expected state with its canary. The
// canary plaintext is deliberately absent: only the digest is carried, and
// the reconciler re-derives the plaintext from (masterKey, assignmentID)
// when it applies.
type AssignmentCommit struct {
	Assignment   campaign.Assignment
	CanaryKey    string
	CanaryDigest canary.Digest
}

// CampaignCommit aggregates everything the store writes in one transaction.
type CampaignCommit struct {
	Campaign    campaign.Campaign
	Teams       []TeamSnapshot
	Scenarios   []ScenarioSnapshot
	Assignments []AssignmentCommit
}

// Input is the roster the caller wants to commit. WindowOpenAt and
// WindowCloseAt bound the competition; ReadyDeadlineAt is one deadline for
// every assignment (per-assignment variation is YAGNI). Disclosure selects
// which task text level the access use case hands out ("low"|"mid"|"high").
type Input struct {
	CampaignID      string
	Name            string
	Disclosure      string
	Teams           []TeamInput
	Scenarios       []ScenarioInput
	WindowOpenAt    time.Time
	WindowCloseAt   time.Time
	ReadyDeadlineAt time.Time
}

// TeamInput is one team in the roster.
type TeamInput struct {
	ID   string
	Name string
}

// ScenarioInput is one scenario in the roster. RevisionID is the published
// scenario revision; DisplayName is how it is presented in this campaign.
type ScenarioInput struct {
	RevisionID  string
	DisplayName string
}

// Result reports what Build committed.
type Result struct {
	CampaignID      string
	AssignmentCount int
}

// UseCase is the build orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	scenarios ScenarioCatalog
	store     CampaignStore
}

// New builds a UseCase over the given ports.
func New(scenarios ScenarioCatalog, store CampaignStore) *UseCase {
	return &UseCase{scenarios: scenarios, store: store}
}

// Build validates the roster, resolves each scenario, expands the matrix, and
// commits. masterKey is the HMAC key the canary values are derived and digested
// under; the same key must reach the reconciler and verify-flag for the chain
// to hold.
func (u *UseCase) Build(ctx context.Context, masterKey []byte, input Input) (Result, error) {
	if err := validate(input); err != nil {
		return Result{}, err
	}

	teams := make([]TeamSnapshot, 0, len(input.Teams))
	for _, team := range input.Teams {
		teams = append(teams, TeamSnapshot{ID: team.ID, Name: team.Name})
	}

	scenarios := make([]ScenarioSnapshot, 0, len(input.Scenarios))
	revisions := make([]scenario.Revision, 0, len(input.Scenarios))
	canaryVariables := make([]string, 0, len(input.Scenarios))
	for _, sc := range input.Scenarios {
		rev, canaryVariable, err := u.scenarios.GetScenario(ctx, sc.RevisionID)
		if errors.Is(err, scenario.ErrNotFound) {
			return Result{}, fmt.Errorf("%w: %s", ErrScenarioNotFound, sc.RevisionID)
		}
		if err != nil {
			return Result{}, fmt.Errorf("buildcampaign: resolve scenario %s: %w", sc.RevisionID, err)
		}
		scenarios = append(scenarios, ScenarioSnapshot{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName})
		revisions = append(revisions, rev)
		canaryVariables = append(canaryVariables, canaryVariable)
	}

	assignments := make([]AssignmentCommit, 0, len(input.Teams)*len(input.Scenarios))
	for _, team := range input.Teams {
		for i, sc := range input.Scenarios {
			revisionID := sc.RevisionID
			rev := revisions[i]
			canaryVariable := canaryVariables[i]

			assignmentID := campaign.DeriveAssignmentID(input.CampaignID, team.ID, revisionID)
			topologyName, err := campaign.DeriveTopologyName(input.CampaignID, team.ID, revisionID, 0)
			if err != nil {
				return Result{}, fmt.Errorf("buildcampaign: derive topology name: %w", err)
			}

			canaryValue := canary.DeriveValue(masterKey, assignmentID)
			canaryDigest := canary.ComputeDigest(masterKey, canaryValue)

			assignments = append(assignments, AssignmentCommit{
				Assignment: campaign.Assignment{
					ID:                 assignmentID,
					CampaignID:         input.CampaignID,
					TeamID:             team.ID,
					ScenarioRevisionID: revisionID,
					SysboxRevision:     rev.BundleRef,
					CanaryVariable:     canaryVariable,
					TopologyName:       topologyName,
					InputsDigest:       string(canaryDigest),
					ReadyDeadlineAt:    input.ReadyDeadlineAt,
					Generation:         0,
				},
				CanaryKey:    canaryVariable,
				CanaryDigest: canaryDigest,
			})
		}
	}

	commit := CampaignCommit{
		Campaign: campaign.Campaign{
			ID:            input.CampaignID,
			Name:          input.Name,
			State:         campaign.StateCommitted,
			Disclosure:    input.Disclosure,
			WindowOpenAt:  input.WindowOpenAt,
			WindowCloseAt: input.WindowCloseAt,
			Version:       1,
		},
		Teams:       teams,
		Scenarios:   scenarios,
		Assignments: assignments,
	}

	if err := u.store.CommitCampaign(ctx, commit); err != nil {
		return Result{}, fmt.Errorf("buildcampaign: commit campaign: %w", err)
	}
	return Result{CampaignID: input.CampaignID, AssignmentCount: len(assignments)}, nil
}

func validate(input Input) error {
	if input.CampaignID == "" {
		return fmt.Errorf("%w: campaign id is empty", ErrInvalidCampaign)
	}
	if input.Name == "" {
		return fmt.Errorf("%w: campaign name is empty", ErrInvalidCampaign)
	}
	if len(input.Teams) == 0 {
		return fmt.Errorf("%w: at least one team is required", ErrInvalidCampaign)
	}
	for _, team := range input.Teams {
		if team.ID == "" {
			return fmt.Errorf("%w: team id is empty", ErrInvalidCampaign)
		}
	}
	if len(input.Scenarios) == 0 {
		return fmt.Errorf("%w: at least one scenario is required", ErrInvalidCampaign)
	}
	for _, sc := range input.Scenarios {
		if sc.RevisionID == "" {
			return fmt.Errorf("%w: scenario revision id is empty", ErrInvalidCampaign)
		}
	}
	return nil
}
