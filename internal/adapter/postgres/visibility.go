package postgres

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

func (s *AssignmentRepository) GetVisibility(ctx context.Context, revision string) (scenario.Visibility, error) {
	rev, _, err := NewScenarioStore(s.pool).GetScenario(ctx, revision)
	if err != nil {
		return scenario.Visibility{}, err
	}
	return scenario.ParseVisibility(rev.Metadata)
}
