package sysbox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type protocolTransport func(*http.Request) (*http.Response, error)

func (f protocolTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func protocolClient(t *testing.T, transport protocolTransport) *Client {
	t.Helper()
	client, err := NewClient("http://protocol.invalid", time.Minute)
	require.NoError(t, err)
	client.http = &http.Client{Transport: transport}
	return client
}
func protocolResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// These are safety invariants rather than assertions that malformed receipts
// must remain accepted. The opt-in report below records that legacy gap.
func TestProtocolDestroyRunNotFoundDoesNotConfirmRelease(t *testing.T) {
	deleted := false
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		switch r.Method {
		case http.MethodPost:
			return protocolResponse(202, `{"run_id":"destroy-1"}`), nil
		case http.MethodGet:
			require.Equal(t, "/v1/runs/destroy-1", r.URL.Path)
			return protocolResponse(404, `{"error":"run unavailable"}`), nil
		default:
			deleted = true
			return protocolResponse(200, `{}`), nil
		}
	})
	require.Error(t, client.Release(t.Context(), "cf-test"))
	require.False(t, deleted, "unavailable execution evidence must not authorize metadata deletion")
}

func TestProtocolDestroyRejectsFailedAndCancelledRuns(t *testing.T) {
	for _, status := range []string{"failed", "cancelled"} {
		t.Run(status, func(t *testing.T) {
			client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodPost {
					return protocolResponse(202, `{"run_id":"destroy-1"}`), nil
				}
				return protocolResponse(200, fmt.Sprintf(`{"status":%q,"error":"execution stopped"}`, status)), nil
			})
			require.ErrorContains(t, client.Destroy(t.Context(), "cf-test"), "execution stopped")
		})
	}
}

// Run with CYBERFIELD_SYSBOX_PROTOCOL_REPORT=1 go test ./internal/adapter/sysbox
// -run TestProtocolLegacyReceiptReport -v. This diagnostic intentionally makes
// no assertion that accepting malformed receipts is correct. A hardened adapter
// may reject them without breaking the normal safety suite or this report.
func TestProtocolLegacyReceiptReport(t *testing.T) {
	if os.Getenv("CYBERFIELD_SYSBOX_PROTOCOL_REPORT") != "1" {
		t.Skip("opt-in adapter compatibility report")
	}
	for _, body := range []string{"", "{", `{}`, `{"run_id":""}`} {
		t.Run(fmt.Sprintf("destroy_%q", body), func(t *testing.T) {
			deletes := 0
			client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodDelete {
					deletes++
					return protocolResponse(200, `{}`), nil
				}
				return protocolResponse(202, body), nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			err := client.Release(ctx, "cf-test")
			t.Logf("destroy receipt=%q release_error=%v metadata_deletes=%d; acceptance is legacy behavior, not completion evidence", body, err, deletes)
		})
	}
	for _, body := range []string{"{", `{}`, `{"run_id":"apply-1"}`} {
		t.Run(fmt.Sprintf("apply_%q", body), func(t *testing.T) {
			reads := 0
			client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					reads++
				}
				return protocolResponse(202, body), nil
			})
			err := client.Apply(t.Context(), "cf-test", "sha256:example", nil)
			t.Logf("apply receipt=%q error=%v run_reads=%d; current apply result does not expose a durable receipt", body, err, reads)
		})
	}
}
