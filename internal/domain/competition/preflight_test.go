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

// 62c8bab 把准备矩阵从硬编码 2×2 改为「队与题各至少一个」，但只改了领域服务与
// 持久层，preflight 仍要求恰好 2×2——1 队 1 题的 trial 因此在 prepare 之前就被
// preflight 这道闸挡住。矩阵规模判定应与 BeginPreparation 一致。
//
// 注意：network.capacity 是「地址池至少预留 4 个」的固定下限，与矩阵规模无关，
// 这里对每种矩阵都保留合法池（4），只考察 pilot.matrix 这一项。
func TestEvaluatePreflightAcceptsAnyNonEmptyMatrix(t *testing.T) {
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)
	for name, size := range map[string][2]int{
		"1 队 1 题": {1, 1},
		"1 队 2 题": {1, 2},
		"2 队 2 题": {2, 2},
		"3 队 1 题": {3, 1},
	} {
		t.Run(name, func(t *testing.T) {
			teams, challenges := size[0], size[1]
			input := validPilotPreflightInput(now)
			input.Teams = teams
			input.Challenges = input.Challenges[:challenges]

			report := EvaluatePreflight(input)

			require.True(t, checkPassed(report, "pilot.matrix"),
				"%d 队 × %d 题应当被接受", teams, challenges)
		})
	}
}

func TestEvaluatePreflightRejectsEmptyMatrix(t *testing.T) {
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)
	for name, size := range map[string][2]int{
		"0 队 2 题": {0, 2},
		"2 队 0 题": {2, 0},
		"0 队 0 题": {0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			input := validPilotPreflightInput(now)
			input.Teams = size[0]
			input.Challenges = input.Challenges[:size[1]]

			report := EvaluatePreflight(input)

			require.False(t, checkPassed(report, "pilot.matrix"),
				"空矩阵必须被拒绝：没有队或没有题就没有可准备的 item")
		})
	}
}

// network.capacity 原本硬编码 >= 4，是 2×2 时代的残留。SandboxCIDRs 是**空闲**
// 容量（network_allocator.go: totalCIDRs-usedCIDRs），而 insertPreparationAttemptTx
// 每个 item 各占一个 lease，所以门槛必须是 teams×challenges：
//   - 3×3 只有 4 个空闲 CIDR 时，preflight 会放过，然后在
//     BeginCompetitionPreparation 的 allocate attempt network 处炸——正是这道闸
//     该拦住的失败；
//   - 反向也错：1×1 在只剩 1~3 个空闲 CIDR 时被无理由挡住。
func TestEvaluatePreflightScalesNetworkCapacityWithMatrix(t *testing.T) {
	now := time.Date(2026, 8, 18, 5, 0, 0, 0, time.UTC)

	t.Run("容量恰好够用则通过", func(t *testing.T) {
		input := validPilotPreflightInput(now)
		input.Teams = 1
		input.Challenges = input.Challenges[:1]
		input.Network.SandboxCIDRs = 1
		input.Network.RunnerClientAddrs = 1

		require.True(t, checkPassed(EvaluatePreflight(input), "network.capacity"),
			"1×1 需要 1 个 CIDR，有 1 个就该通过")
	})

	t.Run("容量不足则拒绝", func(t *testing.T) {
		input := validPilotPreflightInput(now)
		input.Teams = 3
		input.Challenges = append(input.Challenges, validExtraChallenge("challenge-c"))
		// 3 队 × 3 题 = 9 个 item，但只剩 4 个空闲 CIDR。
		input.Network.SandboxCIDRs = 4
		input.Network.RunnerClientAddrs = 4

		require.False(t, checkPassed(EvaluatePreflight(input), "network.capacity"),
			"3×3 需要 9 个 CIDR，只剩 4 个必须拦住，否则会在 prepare 事务里炸")
	})

	t.Run("runner 地址不足也要拒绝", func(t *testing.T) {
		input := validPilotPreflightInput(now)
		input.Teams = 2
		input.Challenges = input.Challenges[:2]
		input.Network.SandboxCIDRs = 4
		input.Network.RunnerClientAddrs = 3

		require.False(t, checkPassed(EvaluatePreflight(input), "network.capacity"),
			"2×2 需要 4 个 runner 地址，只剩 3 个必须拦住")
	})
}

func validExtraChallenge(id string) ChallengePreflight {
	return ChallengePreflight{
		ChallengeID: id, RevisionID: "revision-" + id,
		RevisionDigest:   "cdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdefcdef",
		Published:        true,
		Validated:        true,
		PlanValid:        true,
		ReservedNetworks: true,
	}
}

func checkPassed(report PreflightReport, name string) bool {
	for _, check := range report.Checks {
		if check.Name == name {
			return check.State == PreflightPassed
		}
	}
	return false
}

func checkNames(checks []PreflightCheck) []string {
	names := make([]string, len(checks))
	for i, check := range checks {
		names[i] = check.Name
	}
	return names
}
