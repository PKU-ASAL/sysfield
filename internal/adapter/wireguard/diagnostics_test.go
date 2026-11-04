package wireguard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type diagnosticTransport func(*http.Request) (*http.Response, error)

func (f diagnosticTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func captureDiagnosticLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &output
}

func TestRequestDiagnosticsRedactErrorsAndPreserveErrorChain(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		kind string
	}{
		{"opaque", errors.New("synthetic-sensitive-detail"), "transport"},
		{"nested-url", &url.Error{Op: "read", URL: "https://example.invalid/?token=synthetic-sensitive-detail", Err: errors.New("synthetic-sensitive-detail")}, "transport"},
		{"canceled", context.Canceled, "canceled"},
		{"deadline", context.DeadlineExceeded, "timeout"},
		{"dns", &net.DNSError{Err: "synthetic-sensitive-detail", Name: "private.invalid"}, "dns"},
		{"network", &net.OpError{Op: "dial", Err: errors.New("synthetic-sensitive-detail")}, "network"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output := captureDiagnosticLog(t)
			client := New("http://dataplane.invalid", &http.Client{Transport: diagnosticTransport(func(*http.Request) (*http.Response, error) {
				return nil, tc.err
			})}, "test-only-wireguard-control-token-0123456789")
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://user:synthetic-sensitive-detail@dataplane.invalid/private?token=synthetic-sensitive-detail", nil)
			require.NoError(t, err)
			_, err = client.do(req)
			require.ErrorIs(t, err, tc.err)
			require.Contains(t, output.String(), "method=GET")
			require.Contains(t, output.String(), `host="dataplane.invalid"`)
			require.Contains(t, output.String(), "error_kind="+tc.kind)
			require.NotContains(t, output.String(), "synthetic-sensitive-detail")
			require.NotContains(t, output.String(), "test-only-wireguard-control-token")
			require.NotContains(t, output.String(), "/private")
		})
	}
}

func TestRequestDiagnosticsRedactMalformedRedirectDetails(t *testing.T) {
	output := captureDiagnosticLog(t)
	client := New("http://dataplane.invalid", &http.Client{Transport: diagnosticTransport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {"http://example.invalid/%ZZ?token=synthetic-sensitive-detail"}}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}, "test-only-wireguard-control-token-0123456789")
	_, _, err := client.Info(t.Context())
	require.Error(t, err)
	require.NotContains(t, output.String(), "synthetic-sensitive-detail")
	require.Contains(t, output.String(), "error_kind=transport")
}

func TestStatusDiagnosticsDoNotLogResponseBody(t *testing.T) {
	output := captureDiagnosticLog(t)
	client := New("http://dataplane.invalid", &http.Client{Transport: diagnosticTransport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Status: "503 Service Unavailable", Header: make(http.Header), Body: io.NopCloser(strings.NewReader("synthetic-private-response")), Request: req}, nil
	})}, "test-only-wireguard-control-token-0123456789")
	_, _, err := client.Info(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "synthetic-private-response") // Existing return semantics are unchanged.
	require.Contains(t, output.String(), "wireguard: info failed status=503")
	require.NotContains(t, output.String(), "synthetic-private-response")
}
