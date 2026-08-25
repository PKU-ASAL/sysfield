package competitionrunner

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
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

type scenarioVerifierFake struct {
	serviceCalls []string
	networkCalls []string
	err          error
}

func (v *scenarioVerifierFake) VerifyServices(_ context.Context, sandboxID string, generation int64) error {
	v.serviceCalls = append(v.serviceCalls, fmt.Sprintf("%s/%d", sandboxID, generation))
	return v.err
}

func (v *scenarioVerifierFake) VerifyNetwork(_ context.Context, sandboxID string, generation int64) error {
	v.networkCalls = append(v.networkCalls, fmt.Sprintf("%s/%d", sandboxID, generation))
	return v.err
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

func TestReadySandboxStillRunsScenarioServiceAndNetworkVerification(t *testing.T) {
	box := readyRunnerSandbox(t, "sandbox-verified", "revision-1", "topology-verified")
	verifier := &scenarioVerifierFake{err: errors.New("declared service is unhealthy")}
	runner := &Runner{Store: &runnerStore{box: box}, Verifier: verifier}
	item := competition.PreparationItem{SandboxID: box.ID(), SandboxGeneration: box.Generation()}

	require.ErrorContains(t, runner.VerifyServices(context.Background(), item), "declared service is unhealthy")
	require.Equal(t, []string{"sandbox-verified/1"}, verifier.serviceCalls)
	require.ErrorContains(t, runner.VerifyNetwork(context.Background(), item), "declared service is unhealthy")
	require.Equal(t, []string{"sandbox-verified/1"}, verifier.networkCalls)
}

func TestScenarioVerificationFailsClosedWithoutVerifier(t *testing.T) {
	box := readyRunnerSandbox(t, "sandbox-no-verifier", "revision-1", "topology-no-verifier")
	runner := &Runner{Store: &runnerStore{box: box}}
	item := competition.PreparationItem{SandboxID: box.ID(), SandboxGeneration: box.Generation()}

	require.Error(t, runner.VerifyServices(context.Background(), item))
	require.Error(t, runner.VerifyNetwork(context.Background(), item))
}

func readyRunnerSandbox(t *testing.T, id, revisionID, topology string) sandbox.Sandbox {
	t.Helper()
	now := time.Now().UTC()
	handle, err := sandbox.NewProviderHandle([]byte(`{"topology":"` + topology + `"}`))
	require.NoError(t, err)
	return mustRehydrateSandbox(t, sandbox.SandboxSnapshot{
		ID: id, RevisionID: revisionID, Provider: "sysbox", Generation: 1, State: sandbox.SandboxReady,
		ProviderHandle: handle, ProviderInstanceKey: topology,
		ProviderOperation: sandbox.ProviderOperation{ExternalID: "run-1", InstanceKey: topology, Status: sandbox.OperationSucceeded, Handle: handle},
		Version:           3, CreatedAt: now, UpdatedAt: now,
	})
}

func mustRehydrateSandbox(t *testing.T, snapshot sandbox.SandboxSnapshot) sandbox.Sandbox {
	t.Helper()
	box, err := sandbox.RehydrateSandbox(snapshot)
	require.NoError(t, err)
	return box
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
