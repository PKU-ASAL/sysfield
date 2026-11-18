package buildcampaign_test

import (
	"context"
	"regexp"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// fakeCatalog resolves revision ids to fixed revisions and canary variables.
type fakeCatalog struct {
	revisions map[string]scenario.Revision
	canaries  map[string][]campaign.FlagSpec
}

func (c *fakeCatalog) GetScenario(_ context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error) {
	rev, ok := c.revisions[revisionID]
	if !ok {
		return scenario.Revision{}, nil, scenario.ErrNotFound
	}
	return rev, c.canaries[revisionID], nil
}

// fakeStore records the commit Build and AddTeam hand it, and returns the
// campaign state AddTeam reads.
type fakeStore struct {
	commit             buildcampaign.CampaignCommit
	addedTeam          buildcampaign.TeamSnapshot
	addedAssignments   []buildcampaign.AssignmentCommit
	pairingAssignments []buildcampaign.AssignmentCommit
	teamState          buildcampaign.TeamState
	snapshots          []buildcampaign.ScenarioSnapshot
	err                error
	addErr             error
}

func (s *fakeStore) CommitCampaign(_ context.Context, commit buildcampaign.CampaignCommit) error {
	s.commit = commit
	return s.err
}

func (s *fakeStore) CreatePairing(_ context.Context, _ buildcampaign.PairingInput, assignments []buildcampaign.AssignmentCommit) (buildcampaign.PairingResult, error) {
	s.pairingAssignments = assignments
	return buildcampaign.PairingResult{}, s.err
}

func (s *fakeStore) AddTeam(_ context.Context, _ string, team buildcampaign.TeamSnapshot, assignments []buildcampaign.AssignmentCommit) (buildcampaign.AddTeamResult, error) {
	s.addedTeam = team
	s.addedAssignments = assignments
	return buildcampaign.AddTeamResult{TeamID: team.ID, AssignmentCount: len(assignments), Created: true}, s.addErr
}

func (s *fakeStore) TeamState(_ context.Context, _ string) (buildcampaign.TeamState, error) {
	return s.teamState, s.err
}

func (s *fakeStore) ScenarioSnapshots(_ context.Context, _ string) ([]buildcampaign.ScenarioSnapshot, error) {
	return s.snapshots, s.err
}

var testMasterKey = []byte("test-master-key")

func validInput() buildcampaign.Input {
	return buildcampaign.Input{
		CampaignID: "spring25",
		Name:       "Spring 2025",
		Disclosure: "low",
		MaxTeams:   10,
		Scenarios: []buildcampaign.ScenarioInput{
			{RevisionID: "sha256:rev1", DisplayName: "RCE 单节点"},
		},
		WindowOpenAt:  time.Date(2026, 9, 6, 9, 0, 0, 0, time.UTC),
		WindowCloseAt: time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC),
	}
}

func catalogWith(flags []campaign.FlagSpec) *fakeCatalog {
	return &fakeCatalog{
		revisions: map[string]scenario.Revision{
			"sha256:rev1": {RevisionID: "sha256:rev1", BundleRef: "sha256:sysbox-rev1"},
		},
		canaries: map[string][]campaign.FlagSpec{"sha256:rev1": flags},
	}
}

func TestBuildCommitsCampaignFrame(t *testing.T) {
	store := &fakeStore{}
	u := buildcampaign.New(catalogWith([]campaign.FlagSpec{{Name: "flag"}}), store)

	result, err := u.Build(t.Context(), testMasterKey, validInput())
	require.NoError(t, err)
	require.Equal(t, "spring25", result.CampaignID)

	require.Equal(t, campaign.StateCommitted, store.commit.Campaign.State)
	require.Equal(t, 10, store.commit.Campaign.MaxTeams)
	require.Len(t, store.commit.Scenarios, 1)
	require.Equal(t, "RCE 单节点", store.commit.Scenarios[0].DisplayName)
	require.Empty(t, store.commit.Teams, "build commits no teams — those are added via AddTeam")
	require.Empty(t, store.commit.Assignments)
}

func TestAddTeamDerivesAssignmentsAndCanaries(t *testing.T) {
	store := &fakeStore{
		teamState: buildcampaign.TeamState{
			WindowCloseAt: time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC),
		},
		snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1", DisplayName: "RCE 单节点"}},
	}
	u := buildcampaign.New(catalogWith([]campaign.FlagSpec{{Name: "flag"}}), store)

	result, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{CampaignID: "spring25", Name: "Team A"})
	require.NoError(t, err)
	require.NotEmpty(t, result.TeamID)
	require.Equal(t, 1, result.AssignmentCount)
	require.Equal(t, "Team A", store.addedTeam.Name)

	require.Len(t, store.addedAssignments, 1)
	a := store.addedAssignments[0].Assignment
	require.Equal(t, "spring25", a.CampaignID)
	require.Equal(t, result.TeamID, a.TeamID)
	require.Equal(t, "sha256:rev1", a.ScenarioRevisionID)
	require.Equal(t, "sha256:sysbox-rev1", a.RuntimeRevision)
	require.Equal(t, []campaign.FlagSpec{{Name: "flag"}}, a.CanaryFlags)
	require.Equal(t, 0, a.Generation)

	require.Len(t, store.addedAssignments[0].FlagInstances, 1)
	wantValue := canary.DeriveValue(testMasterKey, a.ID, a.Generation, "flag")
	require.Equal(t, canary.ComputeDigest(testMasterKey, wantValue), store.addedAssignments[0].FlagInstances[0].Digest)

	wantName, err := campaign.DeriveTopologyName("spring25", result.TeamID, "sha256:rev1", 0)
	require.NoError(t, err)
	require.Equal(t, wantName, a.TopologyName)
}

func TestAddTeamSkipsCanaryWhenScenarioDeclaresNone(t *testing.T) {
	store := &fakeStore{
		teamState: buildcampaign.TeamState{WindowCloseAt: time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)},
		snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}},
	}
	u := buildcampaign.New(catalogWith(nil), store)

	_, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{CampaignID: "spring25"})
	require.NoError(t, err)
	require.Len(t, store.addedAssignments, 1)
	require.Empty(t, store.addedAssignments[0].FlagInstances, "no canary row for a scenario without flags")
}

func TestAddTeamPropagatesTransactionalCapacityError(t *testing.T) {
	store := &fakeStore{addErr: buildcampaign.ErrTeamLimit, snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}}}
	u := buildcampaign.New(catalogWith(nil), store)

	_, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{CampaignID: "spring25"})
	require.ErrorIs(t, err, buildcampaign.ErrTeamLimit)
}

func TestAddTeamCapsReadyDeadlineAtWindowClose(t *testing.T) {
	close := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	store := &fakeStore{
		teamState: buildcampaign.TeamState{WindowCloseAt: close},
		snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}},
	}
	u := buildcampaign.New(catalogWith(nil), store)

	_, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{
		CampaignID:      "spring25",
		ReadyDeadlineAt: close.Add(24 * time.Hour),
	})
	require.NoError(t, err)
	require.Len(t, store.addedAssignments, 1)
	require.True(t, store.addedAssignments[0].Assignment.ReadyDeadlineAt.Equal(close))
}

func TestBuildRejectsMissingScenario(t *testing.T) {
	u := buildcampaign.New(&fakeCatalog{revisions: map[string]scenario.Revision{}, canaries: map[string][]campaign.FlagSpec{}}, &fakeStore{})

	_, err := u.Build(t.Context(), []byte("k"), validInput())
	require.ErrorIs(t, err, buildcampaign.ErrScenarioNotFound)
}

func TestBuildValidatesTheFrame(t *testing.T) {
	u := buildcampaign.New(catalogWith([]campaign.FlagSpec{{Name: "flag"}}), &fakeStore{})

	cases := map[string]func(*buildcampaign.Input){
		"invalid campaign id": func(in *buildcampaign.Input) { in.CampaignID = "测试" },
		"empty name":          func(in *buildcampaign.Input) { in.Name = " " },
		"invalid disclosure":  func(in *buildcampaign.Input) { in.Disclosure = "secret" },
		"negative max teams":  func(in *buildcampaign.Input) { in.MaxTeams = -1 },
		"reversed window":     func(in *buildcampaign.Input) { in.WindowCloseAt = in.WindowOpenAt },
		"no scenarios":        func(in *buildcampaign.Input) { in.Scenarios = nil },
		"empty revision id":   func(in *buildcampaign.Input) { in.Scenarios[0].RevisionID = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			input := validInput()
			mutate(&input)
			_, err := u.Build(t.Context(), []byte("k"), input)
			require.ErrorIs(t, err, buildcampaign.ErrInvalidCampaign)
		})
	}
}

func TestBuildGeneratesCampaignIDWhenOmitted(t *testing.T) {
	store := &fakeStore{}
	u := buildcampaign.New(catalogWith([]campaign.FlagSpec{{Name: "flag"}}), store)
	input := validInput()
	input.CampaignID = ""
	input.Disclosure = ""

	result, err := u.Build(t.Context(), []byte("k"), input)
	require.NoError(t, err)
	require.Regexp(t, regexp.MustCompile(`^cf-[a-f0-9]{16}$`), result.CampaignID)
	require.Equal(t, "low", store.commit.Campaign.Disclosure)
}

func TestBuildDefaultsAndValidatesMode(t *testing.T) {
	store := &fakeStore{snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}}}
	u := buildcampaign.New(catalogWith(nil), store)
	in := validInput()
	in.Mode = ""
	_, err := u.Build(t.Context(), testMasterKey, in)
	require.NoError(t, err)
	require.Equal(t, campaign.ModeOffensive, store.commit.Campaign.Mode)
	in = validInput()
	in.Mode = "invalid"
	_, err = u.Build(t.Context(), testMasterKey, in)
	require.ErrorIs(t, err, buildcampaign.ErrInvalidCampaign)
}

func TestAdversarialEnrollmentOnlyRegistersTeam(t *testing.T) {
	store := &fakeStore{teamState: buildcampaign.TeamState{Mode: campaign.ModeAdversarial, WindowCloseAt: time.Now().Add(time.Hour)}}
	u := buildcampaign.New(catalogWith(nil), store)
	result, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{CampaignID: "c", TeamID: "red"})
	require.NoError(t, err)
	require.Equal(t, "red", result.TeamID)
	require.Zero(t, result.AssignmentCount)
	require.Empty(t, store.addedAssignments)
}

func TestOffensiveEnrollmentCreatesOrderedEnvironmentRecords(t *testing.T) {
	store := &fakeStore{teamState: buildcampaign.TeamState{Mode: campaign.ModeOffensive, MaxActivePerTeam: 1, WindowCloseAt: time.Now().Add(time.Hour)}, snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}}}
	u := buildcampaign.New(catalogWith([]campaign.FlagSpec{{Name: "flag"}}), store)
	result, err := u.AddTeam(t.Context(), testMasterKey, buildcampaign.AddTeamInput{CampaignID: "c", TeamID: "red"})
	require.NoError(t, err)
	require.Equal(t, "red", result.TeamID)
	require.Equal(t, 1, result.AssignmentCount)
	require.Len(t, store.addedAssignments, 1)
	require.Equal(t, "sha256:rev1", store.addedAssignments[0].Assignment.ScenarioRevisionID)
	require.False(t, store.addedAssignments[0].Assignment.Active, "runtime waits for the red team's first login")
}

func TestCreateAdversarialPairingUsesCampaignScenarioOrder(t *testing.T) {
	store := &fakeStore{teamState: buildcampaign.TeamState{Mode: campaign.ModeAdversarial, WindowCloseAt: time.Now().Add(time.Hour)}, snapshots: []buildcampaign.ScenarioSnapshot{{RevisionID: "sha256:rev1"}, {RevisionID: "sha256:rev2"}}}
	catalog := catalogWith(nil)
	catalog.revisions["sha256:rev2"] = scenario.Revision{RevisionID: "sha256:rev2", BundleRef: "bundle-2"}
	u := buildcampaign.New(catalog, store)
	_, err := u.CreatePairing(t.Context(), testMasterKey, buildcampaign.PairingInput{CampaignID: "c", RedTeamID: "red", BlueTeamID: "blue", RevisionIDs: []string{"sha256:rev2", "sha256:rev1"}})
	require.NoError(t, err)
	require.Len(t, store.pairingAssignments, 2)
	require.Equal(t, "sha256:rev1", store.pairingAssignments[0].Assignment.ScenarioRevisionID)
	require.Equal(t, "sha256:rev2", store.pairingAssignments[1].Assignment.ScenarioRevisionID)
}

func (s *fakeStore) ReplaceScenarios(_ context.Context, _ string, _ []string, snapshots []buildcampaign.ScenarioSnapshot) error {
	s.snapshots = snapshots
	return s.err
}
