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
	preparation  competition.Preparation
	teams        []competition.Team
	challenges   []competition.Challenge
	box          sandbox.Sandbox
	requestedID  string
	destroyCalls int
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
func (s *runnerStore) GetSandbox(_ context.Context, id string) (sandbox.Sandbox, error) {
	s.requestedID = id
	return s.box, nil
}
func (s *runnerStore) RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error) {
	s.destroyCalls++
	return s.box, nil
}

func TestProvisionObservesPersistedAttemptIdentityWithoutAllocating(t *testing.T) {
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
	runner := &Runner{Store: store}

	id, generation, err := runner.Provision(context.Background(), competition.PreparationItem{
		PreparationID:     p.ID,
		TeamID:            "team-1",
		ChallengeID:       "challenge-1",
		SandboxID:         box.ID(),
		SandboxGeneration: box.Generation(),
		Attempt:           1,
	})

	require.NoError(t, err)
	require.Equal(t, box.ID(), id)
	require.Equal(t, box.Generation(), generation)
	require.Equal(t, box.ID(), store.requestedID)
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

func TestRetireWaitsForDurableSandboxCleanup(t *testing.T) {
	box, err := sandbox.NewSandbox("sandbox-old", "revision-1", "sysbox")
	require.NoError(t, err)
	store := &runnerStore{box: box}
	runner := &Runner{Store: store, Retry: time.Second}
	item := competition.PreparationItem{SandboxID: box.ID(), SandboxGeneration: box.Generation(), Attempt: 1}

	err = runner.Retire(context.Background(), item)
	var retry *sandbox.RetryAfterError
	require.ErrorAs(t, err, &retry)
	require.Equal(t, 1, store.destroyCalls)

	destroying := box
	_, err = destroying.BeginDestroy()
	require.NoError(t, err)
	store.box = destroying
	err = runner.Retire(context.Background(), item)
	require.ErrorAs(t, err, &retry)
	require.Equal(t, 1, store.destroyCalls, "an in-flight destroy must only be observed")

	require.NoError(t, destroying.MarkDestroyed(destroying.Generation()))
	store.box = destroying
	require.NoError(t, runner.Retire(context.Background(), item))
	require.Equal(t, 1, store.destroyCalls)
}
