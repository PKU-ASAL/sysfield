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
	"encoding/hex"
	"errors"
	"fmt"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

// ErrInvalidCampaign reports a frame that cannot become a campaign: an invalid
// explicit id, name, time window, or missing scenario side of the roster.
var ErrInvalidCampaign = errors.New("比赛参数有误")

// ErrScenarioNotFound reports that a roster named a scenario revision id that
// resolves to no published revision — a client mistake (404), distinct from
// the internal errors that should surface as 500.
var ErrScenarioNotFound = errors.New("赛题版本不存在")

// ErrTeamLimit reports that adding another team would exceed the campaign's
// max_teams cap — a client mistake (409).
var ErrTeamLimit = errors.New("队伍数量已达上限")

// ScenarioCatalog resolves a published scenario revision id back to its
// immutable revision and the flag list its bundle declared.
type ScenarioCatalog interface {
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

// CampaignStore commits a whole campaign frame and, separately, one team at a
// time. Every write is idempotent — re-committing the same ids is a no-op.
type PairingInput struct {
	CampaignID, RedTeamID, BlueTeamID string
	RevisionIDs                       []string
}
type PairingResult struct {
	MatchID       string
	AssignmentIDs []string
}

type CampaignStore interface {
	ReplaceScenarios(context.Context, string, []string, []ScenarioSnapshot) error
	CommitCampaign(ctx context.Context, commit CampaignCommit) error
	AddTeam(ctx context.Context, campaignID string, team TeamSnapshot, assignments []AssignmentCommit) (AddTeamResult, error)
	CreatePairing(context.Context, PairingInput, []AssignmentCommit) (PairingResult, error)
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
	ContactEmail, InvitationHash, RequestKey, RequestDigest string
	ID                                                      string
	Name                                                    string
	StudentID                                               string
	Issuer                                                  string
	MemberUserID                                            string
	// AccessCodeHash is transient admission evidence, never a stored team attribute.
	AccessCodeHash string
}

// ScenarioSnapshot is one frozen scenario row: which published revision the
// campaign committed to and the display name to present it under.
type ScenarioSnapshot struct {
	Release     *release.Rule `json:"release,omitempty"`
	RevisionID  string        `json:"revision_id"`
	DisplayName string        `json:"display_name"`
}

// AssignmentCommit pairs one assignment's expected state with its flag
// digests. The plaintexts are deliberately absent: only the digests are
// carried, and the reconciler re-derives each plaintext from
// (masterKey, assignmentID, generation, flagName) when it applies.
type AssignmentCommit struct {
	Assignment    campaign.Assignment
	FlagInstances []canary.Instance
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

// TeamState supplies creation inputs; capacity is enforced inside AddTeam's transaction.
type TeamState struct {
	MaxActivePerTeam int
	Mode             campaign.Mode
	WindowCloseAt    time.Time
}

// Input is the campaign frame the caller wants to commit. WindowOpenAt and
// WindowCloseAt bound the competition; ReadyDeadlineAt is the fallback deadline
// for teams added later. Disclosure selects which task text level the access
// use case hands out ("low"|"mid"|"high"). MaxTeams caps the team count (0 =
// unlimited).
type Input struct {
	CampaignID           string
	Name                 string
	Disclosure           string
	MaxTeams             int
	ResetMax             int
	ResetCooldownSeconds int
	Mode                 campaign.Mode
	Scenarios            []ScenarioInput
	WindowOpenAt         time.Time
	WindowCloseAt        time.Time
}

// ScenarioInput is one scenario in the roster. RevisionID is the published
// scenario revision; DisplayName is how it is presented in this campaign.
type ScenarioInput struct {
	Release     *release.Rule `json:"release,omitempty"`
	RevisionID  string        `json:"revision_id"`
	DisplayName string        `json:"display_name"`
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
	ContactEmail, InvitationHash, RequestKey, RequestDigest string
	CampaignID                                              string
	TeamID                                                  string
	Name                                                    string
	StudentID                                               string
	Issuer                                                  string
	MemberUserID                                            string
	AccessCodeHash                                          string
	ReadyDeadlineAt                                         time.Time
}

// AddTeamResult reports what AddTeam committed.
type AddTeamResult struct {
	TeamID          string
	AssignmentCount int
	Created         bool
}

// UseCase is the build orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	coordinator coordination.ResourceCoordinator
	scenarios   ScenarioCatalog
	store       CampaignStore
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
	if input.Mode == "" {
		input.Mode = campaign.ModeOffensive
	}
	if err := validate(input); err != nil {
		return Result{}, err
	}

	rules := make([]release.Scenario, 0, len(input.Scenarios))
	for _, sc := range input.Scenarios {
		rule := release.Rule{}
		if sc.Release != nil {
			rule = *sc.Release
		}
		rules = append(rules, release.Scenario{RevisionID: sc.RevisionID, Rule: rule})
	}
	if err := release.Validate(rules); err != nil {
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
			Mode:          input.Mode,
			Disclosure:    input.Disclosure,
			WindowOpenAt:  input.WindowOpenAt,
			WindowCloseAt: input.WindowCloseAt,
			MaxTeams:      input.MaxTeams,
			ResetMax:      input.ResetMax, ResetCooldownSeconds: input.ResetCooldownSeconds,
			Version: 1,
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
	if input.MemberUserID != "" && (input.TeamID != "" || input.StudentID != "" || input.Issuer != "") {
		return AddTeamResult{}, ErrInvalidCampaign
	}
	if (input.StudentID == "") != (input.Issuer == "") {
		return AddTeamResult{}, Invalid("统一认证来源和学号必须同时填写")
	}
	state, err := u.store.TeamState(ctx, input.CampaignID)
	if err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: team state %s: %w", input.CampaignID, err)
	}

	teamID := input.TeamID
	if input.MemberUserID != "" {
		teamID = ""
	}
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
		return AddTeamResult{}, Invalid("队伍标识只能包含小写字母、数字和连字符")
	}
	// Adversarial assignments require a fixed blue pairing. Offensive teams
	// receive their ordered red environments when enrolled; runtime starts only
	// after the campaign is opened.
	if state.Mode == campaign.ModeAdversarial {
		team := TeamSnapshot{ID: teamID, Name: input.Name, StudentID: input.StudentID, Issuer: input.Issuer, MemberUserID: input.MemberUserID, AccessCodeHash: input.AccessCodeHash, ContactEmail: input.ContactEmail, InvitationHash: input.InvitationHash, RequestKey: input.RequestKey, RequestDigest: input.RequestDigest}
		result, err := u.store.AddTeam(ctx, input.CampaignID, team, nil)
		if err != nil {
			return AddTeamResult{}, fmt.Errorf("buildcampaign: register team %s: %w", teamID, err)
		}
		return result, nil
	}

	snapshots, err := u.store.ScenarioSnapshots(ctx, input.CampaignID)
	if err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: scenario snapshots %s: %w", input.CampaignID, err)
	}
	if len(snapshots) == 0 {
		return AddTeamResult{}, Invalid("比赛尚未添加赛题")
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
	if state.Mode == campaign.ModeOffensive {
		for i := range assignments {
			assignments[i].Assignment.Active = false
		}
	}

	team := TeamSnapshot{ID: teamID, Name: input.Name, StudentID: input.StudentID, Issuer: input.Issuer, MemberUserID: input.MemberUserID, AccessCodeHash: input.AccessCodeHash, ContactEmail: input.ContactEmail, InvitationHash: input.InvitationHash, RequestKey: input.RequestKey, RequestDigest: input.RequestDigest}
	result, err := u.store.AddTeam(ctx, input.CampaignID, team, assignments)
	if err != nil {
		return AddTeamResult{}, fmt.Errorf("buildcampaign: add team %s: %w", teamID, err)
	}
	return result, nil
}

// CreatePairing creates every selected scenario environment for a fixed
// adversarial red-blue pair as one transaction. Omitted revisions select the
// complete campaign roster in its published order.
func (u *UseCase) CreatePairing(ctx context.Context, masterKey []byte, in PairingInput) (PairingResult, error) {
	if in.RedTeamID == "" || in.BlueTeamID == "" || in.RedTeamID == in.BlueTeamID {
		return PairingResult{}, ErrInvalidCampaign
	}
	state, err := u.store.TeamState(ctx, in.CampaignID)
	if err != nil {
		return PairingResult{}, err
	}
	if state.Mode != campaign.ModeAdversarial {
		return PairingResult{}, ErrInvalidCampaign
	}
	roster, err := u.store.ScenarioSnapshots(ctx, in.CampaignID)
	if err != nil {
		return PairingResult{}, err
	}
	selected := make(map[string]bool, len(in.RevisionIDs))
	for _, revision := range in.RevisionIDs {
		if revision == "" || selected[revision] {
			return PairingResult{}, ErrInvalidCampaign
		}
		selected[revision] = true
	}
	inputs := make([]ScenarioInput, 0, len(roster))
	for _, scenario := range roster {
		if len(in.RevisionIDs) == 0 || selected[scenario.RevisionID] {
			inputs = append(inputs, ScenarioInput{RevisionID: scenario.RevisionID, DisplayName: scenario.DisplayName})
		}
	}
	if len(inputs) == 0 || len(in.RevisionIDs) > 0 && len(inputs) != len(selected) {
		return PairingResult{}, ErrInvalidCampaign
	}
	_, resolved, err := u.resolveScenarios(ctx, inputs)
	if err != nil {
		return PairingResult{}, err
	}
	assignments, err := deriveTeamAssignments(masterKey, in.CampaignID, in.RedTeamID, state.WindowCloseAt, state.MaxActivePerTeam, resolved)
	if err != nil {
		return PairingResult{}, err
	}
	for i := range assignments {
		a := &assignments[i].Assignment
		a.RedTeamID = in.RedTeamID
		a.BlueTeamID = in.BlueTeamID
		a.ParticipantTeams = [2]string{in.RedTeamID, in.BlueTeamID}
	}
	return u.store.CreatePairing(ctx, in, assignments)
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
		snapshots = append(snapshots, ScenarioSnapshot{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName, Release: sc.Release})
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

		names := make([]string, 0, len(sc.flags))
		for _, f := range sc.flags {
			names = append(names, f.Name)
		}
		instances, inputsDigest, err := canary.DeriveInstances(masterKey, assignmentID, 0, names)
		if err != nil {
			return nil, err
		}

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
			FlagInstances: instances,
		})
	}
	return assignments, nil
}

// randomTeamID generates a short random team id.
func randomTeamID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("buildcampaign: generate team id: %w", err)
	}
	return "t-" + hex.EncodeToString(buf), nil
}

func validate(input Input) error {
	if input.ResetMax < 0 || input.ResetMax > 10000 || input.ResetCooldownSeconds < 0 || input.ResetCooldownSeconds > 31536000 {
		return Invalid("重置次数或冷却时间超出允许范围")
	}
	if !input.Mode.Valid() {
		return Invalid("请选择有效的比赛模式")
	}
	if err := campaign.ValidateIdentifier(input.CampaignID); err != nil {
		return Invalid("比赛标识只能包含小写字母、数字和连字符")
	}
	if strings.TrimSpace(input.Name) == "" {
		return Invalid("请填写比赛名称")
	}
	if input.Disclosure != "low" && input.Disclosure != "mid" && input.Disclosure != "high" {
		return Invalid("请选择有效的披露档位")
	}
	if input.MaxTeams < 0 {
		return Invalid("队伍上限不能小于 0")
	}
	if !input.WindowCloseAt.After(input.WindowOpenAt) {
		return Invalid("比赛结束时间须晚于开始时间")
	}
	if len(input.Scenarios) == 0 {
		return Invalid("请至少选择一道赛题")
	}
	for _, sc := range input.Scenarios {
		if sc.RevisionID == "" {
			return Invalid("请选择赛题版本")
		}
	}
	return nil
}
