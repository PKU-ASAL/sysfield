package buildcampaign

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrScenariosFrozen also covers stale roster edits; callers must reload before retrying.
var ErrScenariosFrozen = errors.New("campaign scenarios are frozen or have changed; reload the campaign")

// UpdateScenarios replaces the ordered roster before enrollment. The store checks
// the expected roster and eligibility under the same lock used for enrollment.
func (u *UseCase) UpdateScenarios(ctx context.Context, campaignID string, expected []string, inputs []ScenarioInput) error {
	if len(inputs) == 0 {
		return fmt.Errorf("%w: at least one scenario is required", ErrInvalidCampaign)
	}
	seen := make(map[string]bool)
	for _, input := range inputs {
		if strings.TrimSpace(input.RevisionID) == "" || seen[input.RevisionID] {
			return ErrInvalidCampaign
		}
		seen[input.RevisionID] = true
	}
	snapshots, _, err := u.resolveScenarios(ctx, inputs)
	if err != nil {
		return err
	}
	return u.store.ReplaceScenarios(ctx, campaignID, expected, snapshots)
}
