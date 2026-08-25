package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestInfrastructureEvidenceIsDigestBoundFreshAndMonotonic(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("infrastructure-evidence", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	now := time.Now().UTC().Truncate(time.Microsecond)
	evidence := InfrastructureEvidence{
		RevisionID: revision.ID, RevisionDigest: revision.Digest, ConfigDigest: strings.Repeat("a", 64), AgentID: "host-a", Decision: "ready",
		PlanValid: true, PlanApplicable: true, EnvelopeComplete: true, Capabilities: []string{"docker"},
		RequiredCPU: 2, PhysicalCPU: 8, CPUOvercommitRatio: 4, AvailableCPU: 32, GuestExecAt: now, GuestFileAt: now, ObservedAt: now, ExpiresAt: now.Add(time.Minute),
	}
	require.NoError(t, store.SaveInfrastructureEvidence(ctx, evidence))

	loaded, err := store.GetInfrastructureEvidence(ctx, revision.ID, revision.Digest, now.Add(30*time.Second))
	require.NoError(t, err)
	require.Equal(t, evidence.AgentID, loaded.AgentID)
	require.Equal(t, evidence.Capabilities, loaded.Capabilities)
	require.Equal(t, evidence.PhysicalCPU, loaded.PhysicalCPU)
	require.Equal(t, evidence.CPUOvercommitRatio, loaded.CPUOvercommitRatio)
	require.Equal(t, evidence.AvailableCPU, loaded.AvailableCPU)

	_, err = store.GetInfrastructureEvidence(ctx, revision.ID, strings.Repeat("b", 64), now)
	require.ErrorIs(t, err, ErrInfrastructureEvidenceUnavailable)
	_, err = store.GetInfrastructureEvidence(ctx, revision.ID, revision.Digest, now.Add(2*time.Minute))
	require.ErrorIs(t, err, ErrInfrastructureEvidenceUnavailable)

	stale := evidence
	stale.ObservedAt = now.Add(-time.Minute)
	stale.ExpiresAt = now.Add(time.Minute)
	stale.GuestExecAt = stale.ObservedAt
	stale.GuestFileAt = stale.ObservedAt
	stale.AgentID = "stale-host"
	require.NoError(t, store.SaveInfrastructureEvidence(ctx, stale))
	loaded, err = store.GetInfrastructureEvidence(ctx, revision.ID, revision.Digest, now)
	require.NoError(t, err)
	require.Equal(t, "host-a", loaded.AgentID)
}
