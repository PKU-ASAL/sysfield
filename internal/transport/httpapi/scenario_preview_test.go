package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

// topologyMetadataQueryFake 的同名类型存在于内部测试包 httpapi 中；
// 本文件在外部测试包 httpapi_test 里，需要自己的替身。
type previewTopologyFake struct {
	metadata scenario.TopologyMetadata
	err      error
	seen     string
}

func (q *previewTopologyFake) GetRevisionTopologyMetadata(_ context.Context, revisionID string) (scenario.TopologyMetadata, error) {
	q.seen = revisionID
	return q.metadata, q.err
}

func TestGetRevisionTopologyReturnsMetadata(t *testing.T) {
	want := scenario.TopologyMetadata{
		Version: 1,
		Nodes:   []scenario.TopologyMetadataNode{{ID: "edge", Label: "Edge", Kind: "docker", Zone: "dmz"}},
		Links:   []scenario.TopologyMetadataLink{},
	}
	topology := &previewTopologyFake{metadata: want}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/scenario-revisions/rev-1/topology", nil)
	newAdminServer(httpapi.Dependencies{Application: applicationStub{}, Sandboxes: queryStub{}, Topology: topology}).ServeHTTP(recorder, request)

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	require.Equal(t, "rev-1", topology.seen, "handler must forward the revision from the path")
	var got scenario.TopologyMetadata
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &got))
	require.Equal(t, want, got)
}

func TestGetRevisionTopologyRequiresAdmin(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/scenario-revisions/rev-1/topology", nil)
	// 不经 newAdminServer，因此不带 Authorization 头。
	httpapi.NewServer(httpapi.Dependencies{
		Application: applicationStub{},
		Sandboxes:   queryStub{},
		Topology:    &previewTopologyFake{},
		AdminToken:  "test-admin-token",
	}).ServeHTTP(recorder, request)
	require.Equal(t, http.StatusUnauthorized, recorder.Code)
}

func TestGetRevisionTopologyMapsNotFoundTo404(t *testing.T) {
	// 无 metadata 的场景（test-small 等）会返回 scenario.ErrNotFound，
	// 它必须映射成 404 而不是 500。
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/scenario-revisions/rev-1/topology", nil)
	newAdminServer(httpapi.Dependencies{
		Application: applicationStub{},
		Sandboxes:   queryStub{},
		Topology:    &previewTopologyFake{err: scenario.ErrNotFound},
	}).ServeHTTP(recorder, request)
	require.Equal(t, http.StatusNotFound, recorder.Code, recorder.Body.String())
}
