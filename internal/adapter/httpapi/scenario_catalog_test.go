package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

type revisionCatalog struct {
	scenarioReader
	revisions []scenario.Revision
}

func (c revisionCatalog) ListScenarios(context.Context) ([]scenario.Revision, error) {
	return c.revisions, nil
}

func TestScenarioCatalogPreservesVariantsAndHistoricalRevisions(t *testing.T) {
	revisions := []scenario.Revision{
		{RevisionID: "old-docker", PublishedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Metadata: map[string]string{"name": "same", "substrate": "docker"}},
		{RevisionID: "vm", PublishedAt: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC), Metadata: map[string]string{"name": "same", "substrate": "firecracker"}},
		{RevisionID: "new-docker", PublishedAt: time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC), Metadata: map[string]string{"name": "same", "substrate": "docker"}},
		{RevisionID: "old-unknown", Metadata: map[string]string{"name": "same"}},
	}
	w := httptest.NewRecorder()
	(&Server{scenarios: revisionCatalog{revisions: revisions}}).handleGetScenarioByShort(w, httptest.NewRequest("GET", "/v1/scenarios", nil))
	require.Equal(t, 200, w.Code)
	var result struct {
		Scenarios []map[string]any `json:"scenarios"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Len(t, result.Scenarios, 4)
	byID := map[string]map[string]any{}
	for _, row := range result.Scenarios {
		byID[row["revision_id"].(string)] = row
	}
	require.Equal(t, "docker", byID["old-docker"]["substrate"])
	require.Equal(t, "firecracker", byID["vm"]["substrate"])
	require.Equal(t, "docker", byID["new-docker"]["substrate"])
	require.Equal(t, "2026-10-03T00:00:00Z", byID["new-docker"]["published_at"])
	require.NotContains(t, byID["old-unknown"], "substrate")
}

func TestDeletedScenarioDetailReturnsNotFound(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/v1/scenarios/deleted", nil)
	r.SetPathValue("revision_id", "deleted")
	(&Server{scenarios: visibilityCatalog{err: scenario.ErrNotFound}}).handleGetScenario(w, r)
	require.Equal(t, 404, w.Code)
}

func TestMetadataValidatesOptionalSubstrate(t *testing.T) {
	for _, value := range []string{"docker", "firecracker", "mixed", "libvirt"} {
		metadata, err := parseMetadata([]byte("task_low: task\nsubstrate: " + value + "\n"))
		require.NoError(t, err)
		require.Equal(t, value, metadata["substrate"])
	}
	for _, value := range []string{"unknown", "''", "123", "[docker]"} {
		_, err := parseMetadata([]byte("task_low: task\nsubstrate: " + value + "\n"))
		require.Error(t, err)
	}
}
