package sysbox

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
	"time"
)

func TestResourceInventoryPreservesProviderIdentity(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/topologies/cf-example/resources", r.URL.Path)
		ioWrite(t, w, `{"resources":[{"resource":"node.web","type":"sysbox_node","name":"web","provider":"docker","status":"healthy","observation":{"external_id":"container-123","running":true}},{"resource":"node.vm","type":"node","name":"vm","provider":"libvirt","status":"unknown"}]}`)
	}), time.Minute)
	resources, err := c.Resources(t.Context(), "cf-example")
	require.NoError(t, err)
	require.Len(t, resources, 2)
	require.Equal(t, "container-123", resources[0].ExternalID)
	require.Equal(t, "docker", resources[0].Provider)
	require.Equal(t, "node.web", resources[0].Resource)
	require.Empty(t, resources[1].ExternalID)
	require.Equal(t, "libvirt", resources[1].Provider)
}
func TestResourceInventoryDoesNotHideMissingTopology(t *testing.T) {
	c := newTestClient(t, http.NotFoundHandler(), time.Minute)
	_, err := c.Resources(t.Context(), "missing")
	require.Error(t, err)
}
func TestResourceInventoryRejectsPathInjection(t *testing.T) {
	c, err := NewClient("http://unused.invalid", time.Minute)
	require.NoError(t, err)
	for _, name := range []string{"", "../other", "a/b", "a?b", "a#b"} {
		_, err = c.Resources(t.Context(), name)
		require.Error(t, err)
	}
}
