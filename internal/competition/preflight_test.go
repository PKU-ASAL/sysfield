package competition

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluatePreflightPassesCertifiedPilotWithoutMutatingState(t *testing.T) {
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)
	input := validPilotPreflightInput(now)
	report := EvaluatePreflight(input)
	require.True(t, report.Passed())
	require.Equal(t, int64(2), report.FrozenVersion)
	require.Len(t, report.Checks, 8)
	require.Equal(t, "challenge.challenge-a", report.Checks[2].Name)
	// The caller-owned capability map and challenge slice are not consumed or changed.
	require.True(t, input.Agent.Capabilities["docker"])
	require.Equal(t, "challenge-b", input.Challenges[0].ChallengeID)
}

func TestEvaluatePreflightReturnsAllBoundedFailuresInStableOrder(t *testing.T) {
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)
	input := validPilotPreflightInput(now)
	input.Agent.Capabilities["libvirt"] = false
	input.Network.SandboxCIDRs = 3
	input.Resources.AvailableMemory = 1
	input.Evidence.GuestFileAt = now.Add(-2 * time.Hour)
	report := EvaluatePreflight(input)
	require.False(t, report.Passed())
	require.Equal(t, []string{"competition.identity", "pilot.matrix", "challenge.challenge-a", "challenge.challenge-b", "agent.capabilities", "network.capacity", "resource.envelope", "provider.evidence"}, checkNames(report.Checks))
	for _, check := range report.Checks {
		require.NotEmpty(t, check.Action)
		require.NotEmpty(t, check.Class)
	}
}

func validPilotPreflightInput(now time.Time) PreflightInput {
	return PreflightInput{
		CompetitionID: "competition-a", FrozenVersion: 2, Teams: 2,
		Challenges: []ChallengePreflight{
			{ChallengeID: "challenge-b", RevisionID: "revision-b", RevisionDigest: "0123456789012345678901234567890123456789012345678901234567890123", Published: true, Validated: true, PlanValid: true, ReservedNetworks: true},
			{ChallengeID: "challenge-a", RevisionID: "revision-a", RevisionDigest: "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd", Published: true, Validated: true, PlanValid: true, ReservedNetworks: true},
		},
		Agent:     AgentPreflight{Online: true, CanOwnAll: true, Capabilities: map[string]bool{"docker": true, "firecracker": true, "libvirt": true, "network": true, "tap": true, "veth": true, "guest-exec": true, "guest-files": true}},
		Network:   NetworkPreflight{SandboxCIDRs: 4, RunnerClientAddrs: 4, ReservedConfigured: true},
		Resources: ResourcePreflight{RequiredCPU: 10, AvailableCPU: 10, RequiredMemory: 10, AvailableMemory: 10, RequiredDisk: 10, AvailableDisk: 10, RequiredArtifact: 10, AvailableArtifact: 10},
		Evidence:  EvidencePreflight{GuestExecAt: now.Add(-time.Minute), GuestFileAt: now.Add(-time.Minute), MaxAge: time.Hour}, Now: now,
	}
}

func checkNames(checks []PreflightCheck) []string {
	names := make([]string, len(checks))
	for i, check := range checks {
		names[i] = check.Name
	}
	return names
}
