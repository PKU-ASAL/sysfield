package sysbox

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type protocolTransport func(*http.Request) (*http.Response, error)

func (f protocolTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func protocolClient(t *testing.T, transport protocolTransport) *Client {
	t.Helper()
	client, err := NewClient("http://protocol.invalid")
	require.NoError(t, err)
	client.http = &http.Client{Transport: transport}
	return client
}
func protocolResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestMissingRunDoesNotConfirmDestroy(t *testing.T) {
	c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, r.Method)
		return protocolResponse(404, `{"error":"run unavailable"}`), nil
	})
	_, err := c.ObserveOperation(t.Context(), "run-1", "cf-test", "key-1")
	require.Error(t, err)
}
