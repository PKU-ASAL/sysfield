package sysbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGuestExecutorExecAuthenticatesEscapesAndDecodesBinaryResult(t *testing.T) {
	t.Parallel()
	stdout := []byte{0, 1, 2, 255}
	stderr := []byte{255, 0, 10}
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer secret-token", r.Header.Get("Authorization"))
		require.Equal(t, "admin", r.Header.Get("X-Sysbox-Roles"))
		switch {
		case r.Method == http.MethodPost && r.URL.EscapedPath() == "/v1/topologies/campus%2Fwest/nodes/web%20one/executions":
			require.Equal(t, "application/json", r.Header.Get("Content-Type"))
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"argv":["sh","-c","exit 7"],"environment":{"A":"B"},"working_directory":"/tmp","timeout_seconds":9}`, string(body))
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"exec/one","status":"queued"}`)
		case r.Method == http.MethodGet && r.URL.EscapedPath() == "/v1/executions/exec%2Fone":
			if polls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"id":"exec/one","status":"running"}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":"exec/one","status":"completed","result_class":"exit","result":{"exit_code":7,"stdout":%q,"stderr":%q,"encoding":"base64","truncated":true}}`, base64.StdEncoding.EncodeToString(stdout), base64.StdEncoding.EncodeToString(stderr))
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()

	executor, err := NewGuestExecutor(server.URL, server.Client(), "secret-token", time.Millisecond, 3)
	require.NoError(t, err)
	result, err := executor.Exec(context.Background(), "campus/west", "web one", GuestExecRequest{
		Argv: []string{"sh", "-c", "exit 7"}, Environment: map[string]string{"A": "B"}, WorkingDirectory: "/tmp", TimeoutSeconds: 9,
	})
	require.NoError(t, err)
	require.Equal(t, 7, result.ExitCode)
	require.Equal(t, stdout, result.Stdout)
	require.Equal(t, stderr, result.Stderr)
	require.True(t, result.Truncated)
}

func TestGuestExecutorClassifiesTerminalStates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status string
		class  GuestTerminalStatus
	}{
		{"failed", GuestFailed},
		{"cancelled", GuestCancelled},
	}
	for _, tc := range tests {
		t.Run(tc.status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
					return
				}
				_, _ = fmt.Fprintf(w, `{"id":"e1","status":%q,"error":"guest unavailable"}`, tc.status)
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 2)
			require.NoError(t, err)
			result, err := executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
			require.Error(t, err)
			require.Equal(t, tc.class, result.Status)
			require.NotContains(t, err.Error(), "token")
		})
	}
}

func TestGuestExecutorCancelsRemoteExecutionWhenContextEnds(t *testing.T) {
	t.Parallel()
	pollSeen := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/executions"):
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
		case r.Method == http.MethodGet:
			pollSeen <- struct{}{}
			_, _ = io.WriteString(w, `{"id":"e1","status":"running"}`)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
			cancelled <- struct{}{}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"cancelled"}`)
		}
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", 50*time.Millisecond, 20)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, execErr := executor.Exec(ctx, "topo", "node", GuestExecRequest{Argv: []string{"sleep", "10"}})
		done <- execErr
	}()
	<-pollSeen
	cancel()
	require.ErrorIs(t, <-done, context.Canceled)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("remote cancellation was not requested")
	}
}

func TestGuestExecutorStopsAfterBoundedPolling(t *testing.T) {
	t.Parallel()
	var polls atomic.Int32
	cancelled := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel") {
			cancelled <- struct{}{}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"cancelled"}`)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
			return
		}
		polls.Add(1)
		_, _ = io.WriteString(w, `{"id":"e1","status":"running"}`)
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 2)
	require.NoError(t, err)
	_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
	require.ErrorIs(t, err, ErrGuestPollLimit)
	require.EqualValues(t, 2, polls.Load())
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("poll exhaustion did not cancel remote execution")
	}
}

func TestGuestExecutorPollBudgetCoversDeclaredCommandTimeout(t *testing.T) {
	executor := &GuestExecutor{pollInterval: 250 * time.Millisecond, maxPolls: 240}

	require.Equal(t, 240, executor.pollLimit(5))
	require.GreaterOrEqual(t, executor.pollLimit(120), 500)
	require.LessOrEqual(t, executor.pollLimit(3600), 15000)
}

func TestGuestExecutorCompletedRequiresExitResultClass(t *testing.T) {
	t.Parallel()
	for _, resultClass := range []string{"", "transport"} {
		resultClass := resultClass
		t.Run(resultClass, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
					return
				}
				_, _ = fmt.Fprintf(w, `{"id":"e1","status":"completed","result_class":%q,"result":{"encoding":"base64"}}`, resultClass)
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
			require.NoError(t, err)
			_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
			require.ErrorIs(t, err, ErrGuestProtocol)
		})
	}
}

func TestGuestExecutorPutFileUsesRawBodyDigestAndOctalMode(t *testing.T) {
	t.Parallel()
	payload := []byte{0, 1, 255, '\n'}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut:
			require.Equal(t, "/v1/topologies/a%2Fb/nodes/n%20one/files", r.URL.EscapedPath())
			require.Equal(t, "/etc/cyber field/flag", r.URL.Query().Get("path"))
			require.Equal(t, "0400", r.URL.Query().Get("mode"))
			require.Equal(t, "application/octet-stream", r.Header.Get("Content-Type"))
			require.Equal(t, "Bearer token", r.Header.Get("Authorization"))
			require.Equal(t, "admin", r.Header.Get("X-Sysbox-Roles"))
			digest := sha256Hex(payload)
			require.Equal(t, digest, r.Header.Get("X-Content-SHA256"))
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.True(t, bytes.Equal(payload, body))
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"put/1","status":"queued"}`)
		case r.Method == http.MethodGet:
			require.Equal(t, "/v1/file-operations/put%2F1", r.URL.EscapedPath())
			_, _ = io.WriteString(w, `{"id":"put/1","status":"completed"}`)
		default:
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
	require.NoError(t, err)
	err = executor.PutFile(context.Background(), "a/b", "n one", "/etc/cyber field/flag", 0400, payload)
	require.NoError(t, err)
}

func TestGuestExecutorPutFileClassifiesTerminalAndCancelsNonterminalFailures(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		pollBody   string
		pollStatus int
		wantCancel bool
	}{
		{name: "failed", pollBody: `{"id":"p1","status":"failed","error":"install failed"}`, pollStatus: 200},
		{name: "cancelled", pollBody: `{"id":"p1","status":"cancelled"}`, pollStatus: 200},
		{name: "identity mismatch", pollBody: `{"id":"other","status":"running"}`, pollStatus: 200, wantCancel: true},
		{name: "transport status", pollBody: `gateway unavailable`, pollStatus: 502, wantCancel: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var cancelled atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPut:
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"p1","status":"queued"}`)
				case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel"):
					cancelled.Store(true)
					w.WriteHeader(http.StatusAccepted)
				case r.Method == http.MethodGet:
					w.WriteHeader(tc.pollStatus)
					_, _ = io.WriteString(w, tc.pollBody)
				}
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
			require.NoError(t, err)
			err = executor.PutFile(context.Background(), "topo", "node", "/tmp/file", 0600, []byte("x"))
			require.Error(t, err)
			require.Equal(t, tc.wantCancel, cancelled.Load())
		})
	}
}

func TestGuestExecutorPutFileCancelsOnPollLimitAndContextCancellation(t *testing.T) {
	t.Parallel()
	for _, cancelContext := range []bool{false, true} {
		cancelContext := cancelContext
		t.Run(fmt.Sprint(cancelContext), func(t *testing.T) {
			cancelled := make(chan struct{}, 1)
			pollSeen := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPut:
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"p1","status":"queued"}`)
				case r.Method == http.MethodPost:
					cancelled <- struct{}{}
					w.WriteHeader(http.StatusAccepted)
				case r.Method == http.MethodGet:
					pollSeen <- struct{}{}
					_, _ = io.WriteString(w, `{"id":"p1","status":"running"}`)
				}
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			if cancelContext {
				executor.maxPolls = 20
				go func() { <-pollSeen; cancel() }()
			} else {
				defer cancel()
			}
			err = executor.PutFile(ctx, "topo", "node", "/tmp/file", 0600, []byte("x"))
			if cancelContext {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.ErrorIs(t, err, ErrGuestPollLimit)
			}
			select {
			case <-cancelled:
			case <-time.After(time.Second):
				t.Fatal("remote file operation was not cancelled")
			}
		})
	}
}

func TestGuestExecutorCancelsExecutionOnProtocolErrorAfterCreation(t *testing.T) {
	t.Parallel()
	for _, pollBody := range []string{
		`{"id":"other","status":"running"}`,
		`{"id":"e1","status":"mystery"}`,
		`{"id":"e1","status":"completed","result_class":"other","result":{"encoding":"base64"}}`,
		`{"id":"e1","status":"completed","result_class":"exit","result":{"encoding":"base64","stdout":"***"}}`,
	} {
		pollBody := pollBody
		t.Run(pollBody, func(t *testing.T) {
			var cancelled atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel") {
					cancelled.Store(true)
					w.WriteHeader(http.StatusAccepted)
					return
				}
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
					return
				}
				_, _ = io.WriteString(w, pollBody)
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
			require.NoError(t, err)
			_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
			require.Error(t, err)
			require.True(t, cancelled.Load())
		})
	}
}

func TestGuestExecutorCancelsExecutionOnPollHTTPError(t *testing.T) {
	t.Parallel()
	var cancelled atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cancel") {
			cancelled.Store(true)
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
			return
		}
		http.Error(w, "unavailable", http.StatusBadGateway)
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
	require.NoError(t, err)
	_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
	require.Error(t, err)
	require.True(t, cancelled.Load())
}

func TestGuestExecutorRequiresExplicitBase64Encoding(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"e1","status":"completed","result_class":"exit","result":{}}`)
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
	require.NoError(t, err)
	_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
	require.ErrorIs(t, err, ErrGuestProtocol)
}

func TestNewGuestExecutorRejectsUnsafeBaseURLs(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"ftp://host", "http://user:pass@host", "http://host?x=1", "http://host#fragment"} {
		_, err := NewGuestExecutor(base, http.DefaultClient, "token", time.Millisecond, 1)
		require.ErrorIs(t, err, ErrGuestProtocol)
	}
	_, err := NewGuestExecutor("https://host/sysbox", http.DefaultClient, "token", time.Millisecond, 1)
	require.NoError(t, err)
}

func TestGuestExecutorValidatesInputsBeforeRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
	require.NoError(t, err)
	_, err = executor.Exec(context.Background(), "", "node", GuestExecRequest{Argv: []string{"true"}})
	require.ErrorIs(t, err, ErrGuestProtocol)
	_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{})
	require.ErrorIs(t, err, ErrGuestProtocol)
	err = executor.PutFile(context.Background(), "topo", "node", "relative", 0600, nil)
	require.ErrorIs(t, err, ErrGuestProtocol)
	err = executor.PutFile(context.Background(), "topo", "node", "/tmp/../file", 0600, nil)
	require.ErrorIs(t, err, ErrGuestProtocol)
	err = executor.PutFile(context.Background(), "topo", "node", "/tmp/file", 01000, nil)
	require.ErrorIs(t, err, ErrGuestProtocol)
	require.Zero(t, requests.Load())
}

func TestGuestExecutorRejectsOversizedFileBeforeRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
	require.NoError(t, err)
	err = executor.PutFile(context.Background(), "topo", "node", "/tmp/file", 0600, make([]byte, (16<<20)+1))
	require.ErrorIs(t, err, ErrGuestProtocol)
	require.Zero(t, requests.Load())
}

func TestGuestExecutorLimitsAndRedactsErrorResponses(t *testing.T) {
	t.Parallel()
	token := "super-secret-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, token+strings.Repeat("x", maxGuestResponseBytes+1))
	}))
	defer server.Close()
	executor, err := NewGuestExecutor(server.URL, server.Client(), token, time.Millisecond, 1)
	require.NoError(t, err)
	_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
	require.Error(t, err)
	require.NotContains(t, err.Error(), token)
	require.Less(t, len(err.Error()), 2048)
}

func TestGuestExecutorRejectsInvalidBase64AndUnknownStatus(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"id":"e1","status":"completed","result":{"encoding":"base64","stdout":"***"}}`,
		`{"id":"e1","status":"mystery"}`,
	} {
		body := body
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusAccepted)
					_, _ = io.WriteString(w, `{"id":"e1","status":"queued"}`)
					return
				}
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			executor, err := NewGuestExecutor(server.URL, server.Client(), "token", time.Millisecond, 1)
			require.NoError(t, err)
			_, err = executor.Exec(context.Background(), "topo", "node", GuestExecRequest{Argv: []string{"true"}})
			require.ErrorIs(t, err, ErrGuestProtocol)
		})
	}
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
