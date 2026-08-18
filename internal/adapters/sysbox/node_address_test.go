package sysbox

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNodeAddressResolverAuthenticatesAndValidatesIdentity(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, request.Method)
		require.Equal(t, "/v1/topologies/topology-a/nodes/web", request.URL.Path)
		require.Equal(t, "Bearer token", request.Header.Get("Authorization"))
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"address":"sysbox_node.web","resource_type":"node","driver":"docker","schema_version":6,"attributes":{"primary_ip":"10.42.0.9"},"status":"present"}`))}, nil
	})}
	resolver, err := NewNodeAddressResolver("http://sysbox.local", client, "token")
	require.NoError(t, err)

	address, err := resolver.ResolveNodeAddress(context.Background(), "topology-a", "web")

	require.NoError(t, err)
	require.Equal(t, "10.42.0.9", address)
}

func TestNodeAddressResolverRejectsMismatchedOrAmbiguousResponse(t *testing.T) {
	for name, body := range map[string]string{
		"wrong identity":  `{"address":"sysbox_node.other","resource_type":"node","driver":"docker","schema_version":6,"attributes":{"primary_ip":"10.42.0.9"},"status":"present"}`,
		"invalid address": `{"address":"sysbox_node.web","resource_type":"node","driver":"docker","schema_version":6,"attributes":{"primary_ip":"not-an-ip"},"status":"present"}`,
	} {
		t.Run(name, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			resolver, err := NewNodeAddressResolver("http://sysbox.local", client, "token")
			require.NoError(t, err)
			_, err = resolver.ResolveNodeAddress(context.Background(), "topology-a", "web")
			require.Error(t, err)
		})
	}
}

func TestNodeAddressResolverAllowsAdditiveResponseFields(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		body := `{"address":"sysbox_node.web","resource_type":"node","driver":"docker","schema_version":6,"attributes":{"primary_ip":"10.42.0.9","future_attribute":true},"status":"present","future_top_level":{"enabled":true}}`
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	resolver, err := NewNodeAddressResolver("http://sysbox.local", client, "token")
	require.NoError(t, err)

	address, err := resolver.ResolveNodeAddress(context.Background(), "topology-a", "web")

	require.NoError(t, err)
	require.Equal(t, "10.42.0.9", address)
}
