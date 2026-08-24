package observation

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type memoryRepository struct {
	source     Source
	sourceList []Source
}

type healthProbeFake struct {
	status Status
	class  string
}

func (p healthProbeFake) ObservationHealth(context.Context, SourceType) (Status, string, error) {
	return p.status, p.class, nil
}

func (m *memoryRepository) UpsertObservationSource(_ context.Context, source Source) error {
	m.source = source
	m.sourceList = append(m.sourceList, source)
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

func TestParseManifestAcceptsTetragonHostAgentReference(t *testing.T) {
	manifest, err := ParseManifest([]byte(`
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}?generation={{ generation }}"
`))
	require.NoError(t, err)
	require.Len(t, manifest.Sources, 1)
	require.Equal(t, SourceTetragon, manifest.Sources[0].Type)
	require.Equal(t, SourceModeHostAgent, manifest.Sources[0].Mode)
}

func TestParseManifestRejectsRawSinkAndUnknownFields(t *testing.T) {
	for name, raw := range map[string]string{
		"raw sink": `version: 1
sources:
  - {id: tetragon-host, type: tetragon, mode: host_agent, scope: sandbox, required: false, external_ref_template: "postgres://events"}
`,
		"unknown": `version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}"
    raw_payloads: true
`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseManifest([]byte(raw))
			require.ErrorIs(t, err, ErrInvalidSource)
		})
	}
}

func TestRegisterSandboxSourcesCreatesBoundedTetragonReference(t *testing.T) {
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	store := &memoryRepository{}
	manifest, err := ParseManifest([]byte(`
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}?generation={{ generation }}"
`))
	require.NoError(t, err)

	sources, err := (&Service{Store: store}).RegisterSandboxSources(context.Background(), SandboxBinding{
		CompetitionID: "competition-a", TeamID: "team-a", ChallengeID: "challenge-a", AssignmentID: "assignment-a",
		SandboxID: "sandbox-a", Generation: 4, Manifest: manifest, StartedAt: now, UpdatedAt: now,
	})

	require.NoError(t, err)
	require.Len(t, sources, 1)
	require.Equal(t, "observation:assignment-a:tetragon-host", sources[0].ID)
	require.Equal(t, SourceTetragon, sources[0].Type)
	require.Equal(t, StatusReady, sources[0].Status)
	require.Equal(t, "tetragon://sandbox/sandbox-a?generation=4", sources[0].ExternalRef)
	require.Equal(t, sources[0], store.sourceList[0])
}

func TestRegisterSandboxSourcesUsesHealthProbeWhenAvailable(t *testing.T) {
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	store := &memoryRepository{}
	manifest, err := ParseManifest([]byte(`
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}"
`))
	require.NoError(t, err)

	sources, err := (&Service{Store: store, Health: healthProbeFake{status: StatusDegraded, class: "health_unreachable"}}).RegisterSandboxSources(context.Background(), SandboxBinding{
		CompetitionID: "competition-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a", Generation: 1, Manifest: manifest, UpdatedAt: now,
	})

	require.NoError(t, err)
	require.Equal(t, StatusDegraded, sources[0].Status)
	require.Equal(t, "health_unreachable", sources[0].FailureClass)
	require.Empty(t, sources[0].ExternalRef)
}

func TestRegisterSandboxSourcesAllowsDeploymentTemplateOverride(t *testing.T) {
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	store := &memoryRepository{}
	manifest, err := ParseManifest([]byte(`
version: 1
sources:
  - id: tetragon-host
    type: tetragon
    mode: host_agent
    scope: sandbox
    required: false
    external_ref_template: "tetragon://sandbox/{{ sandbox_id }}"
`))
	require.NoError(t, err)

	sources, err := (&Service{Store: store, ExternalRefTemplates: map[SourceType]string{
		SourceTetragon: "https://logs.example/tetragon?sandbox={{ sandbox_id }}&assignment={{ assignment_id }}",
	}}).RegisterSandboxSources(context.Background(), SandboxBinding{
		CompetitionID: "competition-a", AssignmentID: "assignment-a", SandboxID: "sandbox-a", Generation: 1, Manifest: manifest, UpdatedAt: now,
	})

	require.NoError(t, err)
	require.Equal(t, "https://logs.example/tetragon?sandbox=sandbox-a&assignment=assignment-a", sources[0].ExternalRef)
}

func TestRolloutBundleRegistersAgentTrajectoryAndSyscallSources(t *testing.T) {
	now := time.Date(2026, time.August, 21, 12, 0, 0, 0, time.UTC)
	store := &memoryRepository{}
	bundle := RolloutBundle{
		ID:                 "rollout-a",
		CompetitionID:      "competition-a",
		TeamID:             "team-a",
		ChallengeID:        "challenge-a",
		AssignmentID:       "assignment-a",
		SandboxID:          "sandbox-a",
		Generation:         3,
		AgentID:            "pi-agent-a",
		SensorID:           "tetragon-a",
		AgentSessionID:     "agent-session-a",
		SensorSessionID:    "sensor-session-a",
		AgentTrajectoryRef: "file:///tmp/trajectory.jsonl",
		SensorTraceRef:     "file:///tmp/syscalls.jsonl",
		StartedAt:          now,
		FinishedAt:         now.Add(2 * time.Minute),
		UpdatedAt:          now.Add(2 * time.Minute),
	}

	sources, err := (&Service{Store: store}).RegisterRollout(context.Background(), bundle)

	require.NoError(t, err)
	require.Len(t, sources, 2)
	require.Equal(t, SourceAgentTrajectory, sources[0].Type)
	require.Equal(t, SourceSyscallTrace, sources[1].Type)
	require.Equal(t, "file:///tmp/trajectory.jsonl", sources[0].ExternalRef)
	require.Equal(t, "file:///tmp/syscalls.jsonl", sources[1].ExternalRef)
	require.Equal(t, "pi-agent-a", sources[0].NodeID)
	require.Equal(t, "tetragon-a", sources[1].NodeID)
	require.Equal(t, 2, len(store.sourceList))
	require.Equal(t, sources[0], store.sourceList[0])
	require.Equal(t, sources[1], store.sourceList[1])
}
