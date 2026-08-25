package tetragon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/stretchr/testify/require"
)

func TestClientReportsUnsupportedWhenDisabled(t *testing.T) {
	client := Client{}
	status, err := client.Health(context.Background())
	require.NoError(t, err)
	require.Equal(t, StatusUnsupported, status.Status)
}

func TestClientReportsReadyFromHealthEndpoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/healthz", r.URL.Path)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	client := Client{Enabled: true, HealthURL: server.URL + "/healthz", HTTP: server.Client()}

	status, err := client.Health(context.Background())
	require.NoError(t, err)
	require.Equal(t, StatusReady, status.Status)
}

func TestClientReportsDegradedWhenHealthEndpointFails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := Client{Enabled: true, HealthURL: server.URL, HTTP: server.Client()}

	status, err := client.Health(context.Background())
	require.NoError(t, err)
	require.Equal(t, StatusDegraded, status.Status)
	require.NotEmpty(t, status.FailureClass)
}

func TestClientRendersExternalRefTemplate(t *testing.T) {
	ref := RenderExternalRef("https://logs.example/query?sandbox={{ sandbox_id }}&generation={{ generation }}", Binding{
		SandboxID: "sandbox-a", AssignmentID: "assignment-a", Generation: 7,
	})
	require.Equal(t, "https://logs.example/query?sandbox=sandbox-a&generation=7", ref)
}

func TestClientImplementsObservationHealthProbe(t *testing.T) {
	client := Client{}
	status, failureClass, err := client.ObservationHealth(context.Background(), observation.SourceTetragon)
	require.NoError(t, err)
	require.Equal(t, observation.StatusUnsupported, status)
	require.Empty(t, failureClass)
}
