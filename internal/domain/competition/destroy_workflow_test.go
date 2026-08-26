package competition

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type destroyStoreFake struct {
	CompetitionLifecycleStore
	competition  Competition
	box          sandbox.Sandbox
	valueIDs     []string
	destroyCalls int
}

func (s *destroyStoreFake) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}

func (s *destroyStoreFake) ListAssignmentsByCompetition(context.Context, string) ([]Assignment, error) {
	return nil, nil
}

func (s *destroyStoreFake) ListCompetitionSandboxIDs(context.Context, string) ([]string, error) {
	return []string{s.box.ID()}, nil
}

func (s *destroyStoreFake) GetSandbox(context.Context, string) (sandbox.Sandbox, error) {
	return s.box, nil
}

func (s *destroyStoreFake) RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error) {
	s.destroyCalls++
	return s.box, nil
}

func (s *destroyStoreFake) ListCompetitionGeneratedValueIDs(context.Context, string) ([]string, error) {
	return append([]string(nil), s.valueIDs...), nil
}

type destroyValueRetirer struct{ ids []string }

func (r *destroyValueRetirer) Retire(_ context.Context, id string) error {
	r.ids = append(r.ids, id)
	return nil
}

func TestDestroyRetiresGeneratedValuesForAllPreparationAttempts(t *testing.T) {
	now := time.Date(2026, 8, 21, 4, 0, 0, 0, time.UTC)
	c := Competition{ID: "pilot", Name: "Pilot", State: CompetitionEnded, Version: 6, CreatedAt: now, UpdatedAt: now}
	box, err := sandbox.NewSandbox("old-attempt", "revision", "sysbox")
	require.NoError(t, err)
	store := &destroyStoreFake{competition: c, box: box, valueIDs: []string{"canary-old", "canary-current"}}
	values := &destroyValueRetirer{}
	service := Service{Store: store, Values: values}

	_, err = service.Destroy(context.Background(), c.ID, c.Version)

	require.NoError(t, err)
	require.Equal(t, []string{"canary-old", "canary-current"}, values.ids)
	require.Equal(t, 1, store.destroyCalls)
}
