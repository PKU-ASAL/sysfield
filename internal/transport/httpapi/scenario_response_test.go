package httpapi

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestRevisionResponseExposesCreatedAt(t *testing.T) {
	created := time.Date(2026, 8, 31, 10, 0, 0, 0, time.UTC)
	revision := scenario.ScenarioRevision{ID: "r1", ScenarioID: "s1", Provider: "sysbox", Source: "topology.hcl", Digest: "d1", CreatedAt: created}
	response := revisionResponse(revision, true)
	require.Equal(t, "2026-08-31T10:00:00Z", response.CreatedAt)
}

func TestRevisionResponseOmitsZeroCreatedAt(t *testing.T) {
	revision := scenario.ScenarioRevision{ID: "r1", ScenarioID: "s1", Provider: "sysbox", Source: "topology.hcl", Digest: "d1"}
	require.Empty(t, revisionResponse(revision, true).CreatedAt)
}
