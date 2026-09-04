package competition

import (
	"fmt"
	"sort"
	"time"
)

const (
	PreflightPassed = "passed"
	PreflightFailed = "failed"
	PreflightClass  = "preflight"
)

type PreflightInput struct {
	CompetitionID string
	FrozenVersion int64
	Teams         int
	Challenges    []ChallengePreflight
	Agent         AgentPreflight
	Network       NetworkPreflight
	Resources     ResourcePreflight
	Evidence      EvidencePreflight
	Now           time.Time
}

type ChallengePreflight struct {
	ChallengeID      string
	RevisionID       string
	RevisionDigest   string
	Published        bool
	Validated        bool
	PlanValid        bool
	ReservedNetworks bool
}

type AgentPreflight struct {
	Online       bool
	CanOwnAll    bool
	Capabilities map[string]bool
}

type NetworkPreflight struct {
	SandboxCIDRs       int
	RunnerClientAddrs  int
	ReservedConfigured bool
}

type ResourcePreflight struct {
	RequiredCPU       int64
	AvailableCPU      int64
	RequiredMemory    int64
	AvailableMemory   int64
	RequiredDisk      int64
	AvailableDisk     int64
	RequiredArtifact  int64
	AvailableArtifact int64
}

type EvidencePreflight struct {
	GuestExecAt time.Time
	GuestFileAt time.Time
	MaxAge      time.Duration
}

// Evaluate is a pure, read-only admission check. Adapters gather the input;
// this function never creates provider, sandbox, network, or job state.
func EvaluatePreflight(input PreflightInput) PreflightReport {
	now := input.Now.UTC()
	report := PreflightReport{ID: fmt.Sprintf("preflight-%s-v%d", input.CompetitionID, input.FrozenVersion), FrozenVersion: input.FrozenVersion, CreatedAt: now}
	add := func(name, state, class, challenge, action string) {
		report.Checks = append(report.Checks, PreflightCheck{Name: name, State: state, Class: class, ChallengeID: challenge, Action: action})
	}
	passFail := func(name string, ok bool, challenge, action string) {
		state := PreflightPassed
		if !ok {
			state = PreflightFailed
		}
		add(name, state, PreflightClass, challenge, action)
	}
	passFail("competition.identity", input.CompetitionID != "" && input.FrozenVersion > 0 && !now.IsZero(), "", "freeze the Competition and provide a valid revision")
	passFail("pilot.matrix", input.Teams >= 1 && len(input.Challenges) >= 1, "", "configure at least one Team and one Challenge")
	challenges := append([]ChallengePreflight(nil), input.Challenges...)
	sort.Slice(challenges, func(i, j int) bool { return challenges[i].ChallengeID < challenges[j].ChallengeID })
	for _, challenge := range challenges {
		valid := challenge.ChallengeID != "" && challenge.RevisionID != "" && len(challenge.RevisionDigest) == 64 && challenge.Published && challenge.Validated && challenge.PlanValid && challenge.ReservedNetworks
		passFail("challenge."+challenge.ChallengeID, valid, challenge.ChallengeID, "publish and validate the Revision, plan it, and resolve reserved networks")
	}
	requiredCaps := []string{"docker", "firecracker", "libvirt", "network", "tap", "veth", "guest-exec", "guest-files"}
	capsOK := true
	for _, capability := range requiredCaps {
		capsOK = capsOK && input.Agent.Capabilities[capability]
	}
	passFail("agent.capabilities", input.Agent.Online && input.Agent.CanOwnAll && capsOK, "", "bring one online Agent with the complete mixed-topology capability set")
	// 准备矩阵每个 item 各占一个沙箱 CIDR 与一个 runner 客户端地址
	// （insertPreparationAttemptTx → allocateNetworkLease），而 SandboxCIDRs /
	// RunnerClientAddrs 报的是**空闲**量。门槛因此必须随矩阵规模走：写死 4 会让
	// 大于 2×2 的矩阵带着不足的容量通过，随后在 prepare 事务里炸；同时又会无理由
	// 挡住 1×1。
	requiredLeases := input.Teams * len(input.Challenges)
	passFail("network.capacity", requiredLeases > 0 && input.Network.SandboxCIDRs >= requiredLeases && input.Network.RunnerClientAddrs >= requiredLeases && input.Network.ReservedConfigured, "", fmt.Sprintf("reserve %d Sandbox CIDRs and %d Runner client addresses", requiredLeases, requiredLeases))
	resourcesOK := input.Resources.AvailableCPU >= input.Resources.RequiredCPU && input.Resources.AvailableMemory >= input.Resources.RequiredMemory && input.Resources.AvailableDisk >= input.Resources.RequiredDisk && input.Resources.AvailableArtifact >= input.Resources.RequiredArtifact
	passFail("resource.envelope", resourcesOK, "", "free the certified CPU, memory, disk, and artifact capacity")
	evidenceOK := input.Evidence.MaxAge > 0 && !input.Evidence.GuestExecAt.IsZero() && !input.Evidence.GuestFileAt.IsZero() && now.Sub(input.Evidence.GuestExecAt) <= input.Evidence.MaxAge && now.Sub(input.Evidence.GuestFileAt) <= input.Evidence.MaxAge
	passFail("provider.evidence", evidenceOK, "", "refresh recent guest-exec and guest-file acceptance evidence")
	return report
}
