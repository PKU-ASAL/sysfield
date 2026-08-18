package observation

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type memoryRepository struct{ source Source }

func (m *memoryRepository) UpsertObservationSource(_ context.Context, source Source) error {
	m.source = source
	return nil
}
func (m *memoryRepository) GetObservationSource(context.Context, string) (Source, error) {
	return m.source, nil
}
func (m *memoryRepository) ListObservationSources(context.Context, string) ([]Source, error) {
	return []Source{m.source}, nil
}

func TestObservationStoresBoundedExternalReferenceOnly(t *testing.T) {
	now := time.Now().UTC()
	store := &memoryRepository{}
	source := Source{ID: "obs-a", CompetitionID: "trial", TeamID: "team-a", ChallengeID: "challenge-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a", Generation: 1, Type: SourceSysArmor, Status: StatusReady, CorrelationID: "external-session-a", ExternalRef: "sysarmor://session/a", UpdatedAt: now}
	got, err := (&Service{Store: store}).Register(context.Background(), source)
	require.NoError(t, err)
	require.Equal(t, source, got)
	require.Equal(t, "sysarmor://session/a", store.source.ExternalRef)
}

func TestObservationNeverCallsMissingDataReady(t *testing.T) {
	source := Source{ID: "obs-a", CompetitionID: "trial", AssignmentID: "assignment-a", SandboxID: "sandbox-a", Generation: 1, Type: SourceFalco, Status: StatusReady, CorrelationID: "session", UpdatedAt: time.Now().UTC()}
	_, err := (&Service{Store: &memoryRepository{}}).Register(context.Background(), source)
	require.ErrorIs(t, err, ErrInvalidSource)
}
