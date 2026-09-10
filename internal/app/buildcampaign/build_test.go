package buildcampaign_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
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
		return scenario.Revision{}, nil, errors.New("fake catalog: scenario not found")
	}
	return rev, c.canaries[revisionID], nil
}

// fakeStore records the commit Build hands it.
type fakeStore struct {
	commit buildcampaign.CampaignCommit
	err    error
}

func (s *fakeStore) CommitCampaign(_ context.Context, commit buildcampaign.CampaignCommit) error {
	s.commit = commit
	return s.err
}

func validInput() buildcampaign.Input {
	return buildcampaign.Input{
		CampaignID: "spring25",
		Name:       "Spring 2025",
		Teams: []buildcampaign.TeamInput{
			{ID: "team-a", Name: "Team A"},
			{ID: "team-b", Name: "Team B"},
		},
		Scenarios: []buildcampaign.ScenarioInput{
			{RevisionID: "sha256:rev1", DisplayName: "RCE 单节点"},
		},
		WindowOpenAt:    time.Date(2026, 9, 6, 9, 0, 0, 0, time.UTC),
		WindowCloseAt:   time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC),
		ReadyDeadlineAt: time.Date(2026, 9, 6, 10, 0, 0, 0, time.UTC),
	}
}

func TestBuildExpandsTheMatrixAndDerivesCanaries(t *testing.T) {
	masterKey := []byte("test-master-key")
	catalog := &fakeCatalog{
		revisions: map[string]scenario.Revision{
			"sha256:rev1": {RevisionID: "sha256:rev1", BundleRef: "sha256:sysbox-rev1"},
		},
		canaries: map[string][]campaign.FlagSpec{"sha256:rev1": {{Name: "flag"}}},
	}
	store := &fakeStore{}
	u := buildcampaign.New(catalog, store)

	result, err := u.Build(t.Context(), masterKey, validInput())
	require.NoError(t, err)
	require.Equal(t, "spring25", result.CampaignID)
	require.Equal(t, 2, result.AssignmentCount)

	require.Equal(t, campaign.StateCommitted, store.commit.Campaign.State)
	require.Equal(t, "Spring 2025", store.commit.Campaign.Name)
	require.Equal(t, "spring25", store.commit.Campaign.ID)

	require.Len(t, store.commit.Teams, 2)
	require.Len(t, store.commit.Scenarios, 1)
	require.Equal(t, "RCE 单节点", store.commit.Scenarios[0].DisplayName)
	require.Len(t, store.commit.Assignments, 2)

	seenTeams := map[string]bool{}
	for _, ac := range store.commit.Assignments {
		a := ac.Assignment
		seenTeams[a.TeamID] = true

		require.Equal(t, "spring25", a.CampaignID)
		require.Equal(t, "sha256:rev1", a.ScenarioRevisionID)
		require.Equal(t, "sha256:sysbox-rev1", a.SysboxRevision,
			"assignment must carry the sysbox revision, not the whole-bundle id")
		require.Equal(t, []campaign.FlagSpec{{Name: "flag"}}, a.CanaryFlags)
		require.Equal(t, 0, a.Generation)
		require.Nil(t, a.Outcome)
		require.Equal(t, validInput().ReadyDeadlineAt, a.ReadyDeadlineAt)

		// The assignment id is the deterministic triple hash.
		require.Equal(t, campaign.DeriveAssignmentID("spring25", a.TeamID, "sha256:rev1"), a.ID)

		// The canary value and digest are deterministic and consistent.
		wantValue := canary.DeriveValue(masterKey, a.ID, "flag")
		require.Equal(t, canary.ComputeDigest(masterKey, wantValue), ac.Canaries[0].Digest)
		require.NotEmpty(t, a.InputsDigest)
		require.Equal(t, "flag", ac.Canaries[0].Key)

		wantName, err := campaign.DeriveTopologyName("spring25", a.TeamID, "sha256:rev1", 0)
		require.NoError(t, err)
		require.Equal(t, wantName, a.TopologyName)
	}
	require.Equal(t, map[string]bool{"team-a": true, "team-b": true}, seenTeams)
}

func TestBuildSkipsCanaryWhenScenarioDeclaresNone(t *testing.T) {
	masterKey := []byte("test-master-key")
	catalog := &fakeCatalog{
		revisions: map[string]scenario.Revision{
			"sha256:rev1": {RevisionID: "sha256:rev1", BundleRef: "sha256:sysbox-rev1"},
		},
		canaries: map[string][]campaign.FlagSpec{"sha256:rev1": nil},
	}
	store := &fakeStore{}
	u := buildcampaign.New(catalog, store)

	input := validInput()
	input.Scenarios[0].RevisionID = "sha256:rev1"

	_, err := u.Build(t.Context(), masterKey, input)
	require.NoError(t, err)
	require.Len(t, store.commit.Assignments, 2)
	for _, ac := range store.commit.Assignments {
		require.Empty(t, ac.Assignment.CanaryFlags)
		require.Empty(t, ac.Canaries, "no canary row must be written for a scenario without flags")
	}
}

func TestBuildRejectsMissingScenario(t *testing.T) {
	catalog := &fakeCatalog{revisions: map[string]scenario.Revision{}, canaries: map[string][]campaign.FlagSpec{}}
	store := &fakeStore{}
	u := buildcampaign.New(catalog, store)

	_, err := u.Build(t.Context(), []byte("k"), validInput())
	require.Error(t, err)
	require.Nil(t, store.commit.Assignments)
}

func TestBuildValidatesTheRoster(t *testing.T) {
	catalog := &fakeCatalog{
		revisions: map[string]scenario.Revision{
			"sha256:rev1": {RevisionID: "sha256:rev1", BundleRef: "sha256:sysbox-rev1"},
		},
		canaries: map[string][]campaign.FlagSpec{"sha256:rev1": {{Name: "flag"}}},
	}
	store := &fakeStore{}
	u := buildcampaign.New(catalog, store)

	cases := map[string]func(*buildcampaign.Input){
		"empty campaign id": func(in *buildcampaign.Input) { in.CampaignID = "" },
		"empty name":        func(in *buildcampaign.Input) { in.Name = "" },
		"no teams":          func(in *buildcampaign.Input) { in.Teams = nil },
		"empty team id":     func(in *buildcampaign.Input) { in.Teams[0].ID = "" },
		"no scenarios":      func(in *buildcampaign.Input) { in.Scenarios = nil },
		"empty revision id": func(in *buildcampaign.Input) { in.Scenarios[0].RevisionID = "" },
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
