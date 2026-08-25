package postgres

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
)

// PreflightEvidenceProvider collects the portions of preflight evidence that
// are available from CyberField's durable scenario. Unknown infrastructure
// evidence is deliberately left false so admission fails closed.
type PreflightEvidenceProvider struct {
	Store interface {
		ListCompetitionTeams(context.Context, string) ([]competition.Team, error)
		ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error)
		GetRevision(context.Context, string) (scenario.ScenarioRevision, error)
		GetInfrastructureEvidence(context.Context, string, string, time.Time) (InfrastructureEvidence, error)
		PreflightNetworkCapacity(context.Context, netip.Prefix) (competition.NetworkPreflight, error)
	}
	Revisions        competition.RevisionEligibility
	RunnerClientPool netip.Prefix
	Now              func() time.Time
}

func (p *PreflightEvidenceProvider) CollectPreflightEvidence(ctx context.Context, competitionID string, frozenVersion int64) (competition.PreflightInput, error) {
	if p == nil || p.Store == nil || p.Revisions == nil || competitionID == "" || frozenVersion < 1 {
		return competition.PreflightInput{}, competition.ErrInvalidCompetitionResource
	}
	teams, err := p.Store.ListCompetitionTeams(ctx, competitionID)
	if err != nil {
		return competition.PreflightInput{}, err
	}
	challenges, err := p.Store.ListCompetitionChallenges(ctx, competitionID)
	if err != nil {
		return competition.PreflightInput{}, err
	}
	now := time.Now().UTC()
	if p.Now != nil {
		now = p.Now().UTC()
	}
	evidence := competition.PreflightInput{CompetitionID: competitionID, FrozenVersion: frozenVersion, Teams: len(teams)}
	evidence.Challenges = make([]competition.ChallengePreflight, 0, len(challenges))
	var agentID string
	allInfrastructure := len(challenges) > 0
	availableSet := false
	for _, challenge := range challenges {
		revision, err := p.Store.GetRevision(ctx, challenge.RevisionID)
		if err != nil {
			return competition.PreflightInput{}, err
		}
		validated, err := p.Revisions.IsCompetitionEligibleRevision(ctx, challenge.RevisionID)
		if err != nil {
			return competition.PreflightInput{}, err
		}
		infrastructure, evidenceErr := p.Store.GetInfrastructureEvidence(ctx, challenge.RevisionID, revision.Digest, now)
		if evidenceErr != nil && !errors.Is(evidenceErr, ErrInfrastructureEvidenceUnavailable) {
			return competition.PreflightInput{}, evidenceErr
		}
		infrastructureReady := evidenceErr == nil && infrastructure.Decision == "ready" && infrastructure.PlanValid && infrastructure.PlanApplicable && infrastructure.EnvelopeComplete
		if !infrastructureReady {
			allInfrastructure = false
		} else {
			if agentID == "" {
				agentID = infrastructure.AgentID
			}
			if agentID != infrastructure.AgentID {
				allInfrastructure = false
			}
			for _, capability := range infrastructure.Capabilities {
				if evidence.Agent.Capabilities == nil {
					evidence.Agent.Capabilities = map[string]bool{}
				}
				evidence.Agent.Capabilities[capability] = true
			}
			multiplier := int64(len(teams))
			evidence.Resources.RequiredCPU += infrastructure.RequiredCPU * multiplier
			evidence.Resources.RequiredMemory += infrastructure.RequiredMemory * multiplier
			evidence.Resources.RequiredDisk += infrastructure.RequiredDisk * multiplier
			evidence.Resources.RequiredArtifact += infrastructure.RequiredArtifact
			if !availableSet {
				evidence.Resources.AvailableCPU = infrastructure.AvailableCPU
				evidence.Resources.AvailableMemory = infrastructure.AvailableMemory
				evidence.Resources.AvailableDisk = infrastructure.AvailableDisk
				evidence.Resources.AvailableArtifact = infrastructure.AvailableArtifact
				evidence.Evidence.GuestExecAt = infrastructure.GuestExecAt
				evidence.Evidence.GuestFileAt = infrastructure.GuestFileAt
				availableSet = true
			} else {
				evidence.Resources.AvailableCPU = min(evidence.Resources.AvailableCPU, infrastructure.AvailableCPU)
				evidence.Resources.AvailableMemory = min(evidence.Resources.AvailableMemory, infrastructure.AvailableMemory)
				evidence.Resources.AvailableDisk = min(evidence.Resources.AvailableDisk, infrastructure.AvailableDisk)
				evidence.Resources.AvailableArtifact = min(evidence.Resources.AvailableArtifact, infrastructure.AvailableArtifact)
				evidence.Evidence.GuestExecAt = earlier(evidence.Evidence.GuestExecAt, infrastructure.GuestExecAt)
				evidence.Evidence.GuestFileAt = earlier(evidence.Evidence.GuestFileAt, infrastructure.GuestFileAt)
			}
		}
		evidence.Challenges = append(evidence.Challenges, competition.ChallengePreflight{
			ChallengeID:    challenge.ID,
			RevisionID:     challenge.RevisionID,
			RevisionDigest: revision.Digest,
			Published:      revision.Bundle != nil,
			Validated:      validated,
			// Sysbox plan and reserved network evidence come from their
			// respective adapters and remain unknown until those are wired.
			PlanValid:        infrastructureReady,
			ReservedNetworks: validated,
		})
	}
	evidence.Agent.Online = allInfrastructure
	evidence.Agent.CanOwnAll = allInfrastructure && agentID != ""
	evidence.Evidence.MaxAge = 24 * time.Hour
	network, err := p.Store.PreflightNetworkCapacity(ctx, p.RunnerClientPool)
	if err != nil {
		return competition.PreflightInput{}, err
	}
	evidence.Network = network
	return evidence, nil
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}
