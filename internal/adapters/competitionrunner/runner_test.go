package competitionrunner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/sandbox"
	"github.com/stretchr/testify/require"
)

type runnerStore struct {
	preparation competition.Preparation
	teams       []competition.Team
	challenges  []competition.Challenge
	box         sandbox.Sandbox
}

func (s *runnerStore) GetPreparation(context.Context, string) (competition.Preparation, error) {
	return s.preparation, nil
}
func (s *runnerStore) ListCompetitionTeams(context.Context, string) ([]competition.Team, error) {
	return s.teams, nil
}
func (s *runnerStore) ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error) {
	return s.challenges, nil
}
func (s *runnerStore) GetSandbox(context.Context, string) (sandbox.Sandbox, error) {
	return s.box, nil
}
func (s *runnerStore) RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error) {
	return s.box, nil
}

type runnerPreparer struct{ ids []string }

func (p runnerPreparer) PrepareScenario(context.Context, string, int) ([]string, error) {
	return p.ids, nil
}

func TestProvisionReturnsStableIdentityBeforeSandboxIsReady(t *testing.T) {
	now := time.Date(2026, time.August, 18, 12, 0, 0, 0, time.UTC)
	p, err := competition.NewPreparation("prep", "competition", 2, 1, "preflight", now)
	require.NoError(t, err)
	box, err := sandbox.NewSandbox("sandbox-1", "revision-1", "sysbox")
	require.NoError(t, err)
	store := &runnerStore{
		preparation: p,
		teams:       []competition.Team{{ID: "team-1"}},
		challenges:  []competition.Challenge{{ID: "challenge-1", RevisionID: "revision-1"}},
		box:         box,
	}
	runner := &Runner{Store: store, Prepare: runnerPreparer{ids: []string{box.ID()}}}

	id, generation, err := runner.Provision(context.Background(), competition.PreparationItem{
		PreparationID: p.ID,
		TeamID:        "team-1",
		ChallengeID:   "challenge-1",
	})

	require.NoError(t, err)
	require.Equal(t, box.ID(), id)
	require.Equal(t, box.Generation(), generation)
}

func TestInitializeTreatsQuarantinedSandboxAsTerminal(t *testing.T) {
	box, err := sandbox.NewSandbox("sandbox-1", "revision-1", "sysbox")
	require.NoError(t, err)
	require.NoError(t, box.Quarantine("provider rejected topology"))
	runner := &Runner{Store: &runnerStore{box: box}}

	err = runner.Initialize(context.Background(), competition.PreparationItem{
		SandboxID:         box.ID(),
		SandboxGeneration: box.Generation(),
	})

	require.Error(t, err)
	var retry *sandbox.RetryAfterError
	require.False(t, errors.As(err, &retry))
}
