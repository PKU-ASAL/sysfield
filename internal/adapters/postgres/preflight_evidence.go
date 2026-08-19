package postgres

import (
	"context"

	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/competition"
)

// PreflightEvidenceProvider collects the portions of preflight evidence that
// are available from CyberField's durable catalog. Unknown infrastructure
// evidence is deliberately left false so admission fails closed.
type PreflightEvidenceProvider struct {
	Store interface {
		ListCompetitionTeams(context.Context, string) ([]competition.Team, error)
		ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error)
		GetRevision(context.Context, string) (catalog.ScenarioRevision, error)
	}
	Revisions competition.RevisionEligibility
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
	evidence := competition.PreflightInput{CompetitionID: competitionID, FrozenVersion: frozenVersion, Teams: len(teams)}
	evidence.Challenges = make([]competition.ChallengePreflight, 0, len(challenges))
	for _, challenge := range challenges {
		revision, err := p.Store.GetRevision(ctx, challenge.RevisionID)
		if err != nil {
			return competition.PreflightInput{}, err
		}
		validated, err := p.Revisions.IsCompetitionEligibleRevision(ctx, challenge.RevisionID)
		if err != nil {
			return competition.PreflightInput{}, err
		}
		evidence.Challenges = append(evidence.Challenges, competition.ChallengePreflight{
			ChallengeID:    challenge.ID,
			RevisionID:     challenge.RevisionID,
			RevisionDigest: revision.Digest,
			Published:      revision.Bundle != nil,
			Validated:      validated,
			// Sysbox plan and reserved network evidence come from their
			// respective adapters and remain unknown until those are wired.
			PlanValid:        false,
			ReservedNetworks: false,
		})
	}
	return evidence, nil
}
