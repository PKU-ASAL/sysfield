// Package buildcampaign turns a published scenario roster into a committed
// campaign, and — since teams are now added dynamically — expands one team into
// its team×scenario assignments. Build commits the campaign frame (scenarios +
// window + max-teams); AddTeam commits one team and its assignments, enforcing
// the campaign's team cap. It is the app-layer use case for C1
// (docs/design/agent-native-and-access.md).
package buildcampaign

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

// ErrInvalidCampaign reports a frame that cannot become a campaign: an invalid
// explicit id, name, time window, or missing scenario side of the roster.
var ErrInvalidCampaign = errors.New("buildcampaign: invalid campaign")

// ErrScenarioNotFound reports that a roster named a scenario revision id that
// resolves to no published revision — a client mistake (404), distinct from
// the internal errors that should surface as 500.
var ErrScenarioNotFound = errors.New("buildcampaign: scenario revision not found")

// ErrTeamLimit reports that adding another team would exceed the campaign's
// max_teams cap — a client mistake (409).
var ErrTeamLimit = errors.New("buildcampaign: team limit reached")

// ScenarioCatalog resolves a published scenario revision id back to its
// immutable revision and the flag list its bundle declared.
type ScenarioCatalog interface {
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

// CampaignStore commits a whole campaign frame and, separately, one team at a
// time. Every write is idempotent — re-committing the same ids is a no-op.
type CampaignStore interface {
	CommitCampaign(ctx context.Context, commit CampaignCommit) error
	AddTeam(ctx context.Context, campaignID string, team TeamSnapshot, assignments []AssignmentCommit) error
	TeamState(ctx context.Context, campaignID string) (TeamState, error)
	ScenarioSnapshots(ctx context.Context, campaignID string) ([]ScenarioSnapshot, error)
}

// externalTeamLookup lets roster imports remain idempotent while keeping the
// internal team ID separate from an external student identity.
type externalTeamLookup interface {
	ExistingTeamID(ctx context.Context, campaignID, issuer, studentID string) (string, bool, error)
}

// TeamSnapshot is one frozen team row: the id plus the name as it was when the
// team was added. StudentID and Issuer are a pending verified OIDC identifier;
// authorization uses the bound member_user_id, never this external attribute.
type TeamSnapshot struct {
	ID        string
	Name      string
	StudentID string
	Issuer    string
}

// ScenarioSnapshot is one frozen scenario row: which published revision the
// campaign committed to and the display name to present it under.
type ScenarioSnapshot struct {
	RevisionID  string
	DisplayName string
}

// CanaryCommit pairs one flag's name with its stored digest.
type CanaryCommit struct {
	Key    string
	Digest canary.Digest
}

// AssignmentCommit pairs one assignment's expected state with its flag
// digests. The plaintexts are deliberately absent: only the digests are
// carried, and the reconciler re-derives each plaintext from
// (masterKey, assignmentID, flagName) when it applies.
type AssignmentCommit struct {
	Assignment campaign.Assignment
	Canaries   []CanaryCommit
}

// CampaignCommit aggregates everything the store writes when a campaign is
// built. Teams and Assignments are empty here — teams are added afterwards via
// AddTeam.
type CampaignCommit struct {
	Campaign    campaign.Campaign
	Scenarios   []ScenarioSnapshot
	Teams       []TeamSnapshot
	Assignments []AssignmentCommit
}

// TeamState is the campaign state AddTeam needs for its limit check.
type TeamState struct {
	MaxTeams         int
	MaxActivePerTeam int
	TeamCount        int
	WindowCloseAt    time.Time
}

// Input is the campaign frame the caller wants to commit. WindowOpenAt and
// WindowCloseAt bound the competition; ReadyDeadlineAt is the fallback deadline
// for teams added later. Disclosure selects which task text level the access
// use case hands out ("low"|"mid"|"high"). MaxTeams caps the team count (0 =
// unlimited).
type Input struct {
	CampaignID    string
	Name          string
	Disclosure    string
	MaxTeams      int
	Scenarios     []ScenarioInput
	WindowOpenAt  time.Time
	WindowCloseAt time.Time
}

// ScenarioInput is one scenario in the roster. RevisionID is the published
// scenario revision; DisplayName is how it is presented in this campaign.
type ScenarioInput struct {
	RevisionID  string
	DisplayName string
}

// Result reports what Build committed.
type Result struct {
	CampaignID string
}

// AddTeamInput is one team to add to an already-built campaign. TeamID may be
// empty, in which case a random id is generated; Name is optional. StudentID,
// when set, records the owning contestant and is the whitelist source of truth.
// ReadyDeadlineAt is the ready deadline for this team's assignments (capped at
// the campaign's window close).
type AddTeamInput struct {
	CampaignID      string
	TeamID          string
	Name            string
	StudentID       string
	Issuer          string
	ReadyDeadlineAt time.Time
}

// AddTeamResult reports what AddTeam committed.
type AddTeamResult struct {
	TeamID          string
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

// Build validates the frame, resolves each scenario, and commits the campaign
// plus its scenario snapshots. It commits no teams — those are added via
// AddTeam. masterKey is retained only for symmetry; no canaries are derived here.
func (u *UseCase) Build(ctx context.Context, masterKey []byte, input Input) (Result, error) {
	if input.CampaignID == "" {
		generated, err := campaign.NewCampaignID()
		if err != nil {
			return Result{}, err
		}
		input.CampaignID = generated
	}
	if strings.TrimSpace(input.Disclosure) == "" {
		input.Disclosure = "low"
	}
	if err := validate(input); err != nil {
		return Result{}, err
	}

	scenarios, _, err := u.resolveScenarios(ctx, input.Scenarios)
	if err != nil {
		return Result{}, err
	}

	commit := CampaignCommit{
		Campaign: campaign.Campaign{
			ID:            input.CampaignID,
			Name:          input.Name,
			State:         campaign.StateCommitted,
			Disclosure:    input.Disclosure,
			WindowOpenAt:  input.WindowOpenAt,
			WindowCloseAt: input.WindowCloseAt,
			MaxTeams:      input.MaxTeams,
			Version:       1,
		},
		Scenarios: scenarios,
	}

	if err := u.store.CommitCampaign(ctx, commit); err != nil {
		return Result{}, fmt.Errorf("buildcampaign: commit campaign: %w", err)
	}
	return Result{CampaignID: input.CampaignID}, nil
}

// AddTeam adds one team to a committed campaign, generating a team id when the
// caller left it empty, deriving the team's team×scenario assignments + canaries,
// and enforcing the campaign's max_teams cap.
func (u *UseCase) AddTeam(ctx context.Context, masterKey []byte, input AddTeamInput) (AddTeamResult, error) {
	if (input.StudentID == "") != (input.Issuer == "") {
		return AddTeamResult{}, fmt.Errorf("%w: team external issuer and student id must be paired", ErrInvalidCampaign)
	}
	state, err := u.store.TeamState(ctx, input.CampaignID)
	if err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: team state %s: %w", input.CampaignID, err)
	}
	if state.MaxTeams > 0 && state.TeamCount >= state.MaxTeams {
		return AddTeamResult{}, fmt.Errorf("%w: %s (%d/%d)", ErrTeamLimit, input.CampaignID, state.TeamCount, state.MaxTeams)
	}

	teamID := input.TeamID
	if teamID == "" && input.StudentID != "" && input.Issuer != "" {
		if lookup, ok := u.store.(externalTeamLookup); ok {
			existing, found, lookupErr := lookup.ExistingTeamID(ctx, input.CampaignID, input.Issuer, input.StudentID)
			if lookupErr != nil {
				return AddTeamResult{}, fmt.Errorf("buildcampaign: lookup external team: %w", lookupErr)
			}
			if found {
				teamID = existing
			}
		}
	}
	if teamID == "" {
		teamID, err = randomTeamID()
		if err != nil {
			return AddTeamResult{}, err
		}
	}
	if err := campaign.ValidateIdentifier(teamID); err != nil {
		return AddTeamResult{}, fmt.Errorf("%w: team id must use lowercase letters, digits, and hyphens", ErrInvalidCampaign)
	}

	snapshots, err := u.store.ScenarioSnapshots(ctx, input.CampaignID)
	if err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: scenario snapshots %s: %w", input.CampaignID, err)
	}
	if len(snapshots) == 0 {
		return AddTeamResult{}, fmt.Errorf("%w: campaign %s has no scenarios", ErrInvalidCampaign, input.CampaignID)
	}

	readyDeadline := input.ReadyDeadlineAt
	if readyDeadline.IsZero() {
		readyDeadline = state.WindowCloseAt
	}
	if !state.WindowCloseAt.IsZero() && readyDeadline.After(state.WindowCloseAt) {
		readyDeadline = state.WindowCloseAt
	}

	inputs := make([]ScenarioInput, 0, len(snapshots))
	for _, s := range snapshots {
		inputs = append(inputs, ScenarioInput{RevisionID: s.RevisionID, DisplayName: s.DisplayName})
	}
	_, resolved, err := u.resolveScenarios(ctx, inputs)
	if err != nil {
		return AddTeamResult{}, err
	}

	assignments, err := deriveTeamAssignments(masterKey, input.CampaignID, teamID, readyDeadline, state.MaxActivePerTeam, resolved)
	if err != nil {
		return AddTeamResult{}, err
	}

	team := TeamSnapshot{ID: teamID, Name: input.Name, StudentID: input.StudentID, Issuer: input.Issuer}
	if err := u.store.AddTeam(ctx, input.CampaignID, team, assignments); err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: add team %s: %w", teamID, err)
	}
	return AddTeamResult{TeamID: teamID, AssignmentCount: len(assignments)}, nil
}

// resolvedScenario pairs a snapshot with its resolved revision + flags.
type resolvedScenario struct {
	snapshot ScenarioSnapshot
	revision scenario.Revision
	flags    []campaign.FlagSpec
}

// resolveScenarios resolves each scenario input to its revision + flags and
// returns the snapshots alongside the resolved data.
func (u *UseCase) resolveScenarios(ctx context.Context, inputs []ScenarioInput) ([]ScenarioSnapshot, []resolvedScenario, error) {
	snapshots := make([]ScenarioSnapshot, 0, len(inputs))
	resolved := make([]resolvedScenario, 0, len(inputs))
	for _, sc := range inputs {
		rev, flags, err := u.scenarios.GetScenario(ctx, sc.RevisionID)
		if errors.Is(err, scenario.ErrNotFound) {
			return nil, nil, fmt.Errorf("%w: %s", ErrScenarioNotFound, sc.RevisionID)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("buildcampaign: resolve scenario %s: %w", sc.RevisionID, err)
		}
		snapshots = append(snapshots, ScenarioSnapshot{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName})
		resolved = append(resolved, resolvedScenario{snapshot: snapshots[len(snapshots)-1], revision: rev, flags: flags})
	}
	return snapshots, resolved, nil
}

// deriveTeamAssignments expands one team across every scenario into its
// assignments and canaries. Flags are digested; the plaintexts are re-derived by
// the reconciler at apply time.
func deriveTeamAssignments(masterKey []byte, campaignID, teamID string, readyDeadline time.Time, maxActivePerTeam int, scenarios []resolvedScenario) ([]AssignmentCommit, error) {
	assignments := make([]AssignmentCommit, 0, len(scenarios))
	for i, sc := range scenarios {
		revisionID := sc.snapshot.RevisionID
		assignmentID := campaign.DeriveAssignmentID(campaignID, teamID, revisionID)
		topologyName, err := campaign.DeriveTopologyName(campaignID, teamID, revisionID, 0)
		if err != nil {
			return nil, fmt.Errorf("buildcampaign: derive topology name: %w", err)
		}

		canaryCommits, inputsDigest := deriveCanaries(masterKey, assignmentID, sc.flags)

		assignments = append(assignments, AssignmentCommit{
			Assignment: campaign.Assignment{
				ID:                 assignmentID,
				CampaignID:         campaignID,
				TeamID:             teamID,
				ScenarioRevisionID: revisionID,
				SysboxRevision:     sc.revision.BundleRef,
				CanaryFlags:        sc.flags,
				TopologyName:       topologyName,
				InputsDigest:       inputsDigest,
				ReadyDeadlineAt:    readyDeadline,
				Generation:         0,
				// 初始只活跃前 max_active_per_team 道题，其余休眠（环境不启动）。
				Active: i < maxActivePerTeam,
			},
			Canaries: canaryCommits,
		})
	}
	return assignments, nil
}

// deriveCanaries derives each flag's plaintext and digest for one assignment,
// and returns the canary commits plus the inputs fingerprint. Flags are sorted
// by name so the fingerprint is independent of declaration order. A scenario
// with no flags yields no commits and an empty fingerprint.
func deriveCanaries(masterKey []byte, assignmentID string, flags []campaign.FlagSpec) ([]CanaryCommit, string) {
	if len(flags) == 0 {
		return nil, ""
	}
	sorted := make([]campaign.FlagSpec, len(flags))
	copy(sorted, flags)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	commits := make([]CanaryCommit, 0, len(sorted))
	h := sha256.New()
	for _, f := range sorted {
		value := canary.DeriveValue(masterKey, assignmentID, f.Name)
		commits = append(commits, CanaryCommit{Key: f.Name, Digest: canary.ComputeDigest(masterKey, value)})
		h.Write([]byte(f.Name))
		h.Write([]byte{0})
		h.Write([]byte(value))
		h.Write([]byte{0})
	}
	return commits, hex.EncodeToString(h.Sum(nil))
}

// randomTeamID generates a short random team id.
func randomTeamID() (string, error) {
	buf := make([]byte, 4)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("buildcampaign: generate team id: %w", err)
	}
	return "t-" + hex.EncodeToString(buf), nil
}

func validate(input Input) error {
	if err := campaign.ValidateIdentifier(input.CampaignID); err != nil {
		return fmt.Errorf("%w: campaign id must use lowercase letters, digits, and hyphens", ErrInvalidCampaign)
	}
	if strings.TrimSpace(input.Name) == "" {
		return fmt.Errorf("%w: campaign name is empty", ErrInvalidCampaign)
	}
	if input.Disclosure != "low" && input.Disclosure != "mid" && input.Disclosure != "high" {
		return fmt.Errorf("%w: disclosure must be low, mid, or high", ErrInvalidCampaign)
	}
	if input.MaxTeams < 0 {
		return fmt.Errorf("%w: max teams cannot be negative", ErrInvalidCampaign)
	}
	if !input.WindowCloseAt.After(input.WindowOpenAt) {
		return fmt.Errorf("%w: window close must be after window open", ErrInvalidCampaign)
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
