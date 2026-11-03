package main

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/stretchr/testify/require"
)

type runtimeDiagnosticsFunc func(context.Context) ([]reconcile.RuntimeDiagnostic, error)

func (f runtimeDiagnosticsFunc) RuntimeDiagnostics(ctx context.Context) ([]reconcile.RuntimeDiagnostic, error) {
	return f(ctx)
}

func TestRuntimeMetricsAggregateWithoutIdentities(t *testing.T) {
	handler := runtimeMetrics(runtimeDiagnosticsFunc(func(ctx context.Context) ([]reconcile.RuntimeDiagnostic, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
		return []reconcile.RuntimeDiagnostic{{Intent: "apply", Status: "running", Operations: 3, OldestAgeSeconds: 90, ErrorOperations: 2, BackoffOperations: 1}, {Intent: "archive", Status: "blocked", Operations: 1, OldestAgeSeconds: 120}}, nil
	}))
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, httptest.NewRequest("GET", "/runtime-metrics", nil))
	require.Equal(t, 200, out.Code)
	require.Contains(t, out.Header().Get("Content-Type"), "text/plain")
	require.Contains(t, out.Body.String(), `cyberfield_runtime_operations{intent="apply",status="running"} 3`)
	require.Contains(t, out.Body.String(), `cyberfield_runtime_oldest_age_seconds{intent="apply",status="running"} 90`)
	require.Contains(t, out.Body.String(), `cyberfield_runtime_error_operations{intent="apply",status="running"} 2`)
	require.Contains(t, out.Body.String(), `cyberfield_runtime_backoff_operations{intent="apply",status="running"} 1`)
	require.Contains(t, out.Body.String(), `cyberfield_runtime_operations{intent="archive",status="blocked"} 1`)
	require.NotContains(t, out.Body.String(), "assignment")
}

func TestRuntimeMetricsUnavailableIsNotEmpty(t *testing.T) {
	out := httptest.NewRecorder()
	runtimeMetrics(runtimeDiagnosticsFunc(func(context.Context) ([]reconcile.RuntimeDiagnostic, error) {
		return nil, errors.New("secret connection details")
	})).ServeHTTP(out, httptest.NewRequest("GET", "/runtime-metrics", nil))
	require.Equal(t, 503, out.Code)
	require.NotContains(t, out.Body.String(), "secret")
	require.NotContains(t, out.Body.String(), "cyberfield_runtime_operations")
}

func TestRuntimeMetricsEmptyAndBoundedVocabulary(t *testing.T) {
	for _, records := range [][]reconcile.RuntimeDiagnostic{nil, {{Intent: "customer-supplied", Status: "running", Operations: 1}}, {{Intent: "apply", Status: "succeeded", Operations: 1}}} {
		out := httptest.NewRecorder()
		runtimeMetrics(runtimeDiagnosticsFunc(func(context.Context) ([]reconcile.RuntimeDiagnostic, error) { return records, nil })).ServeHTTP(out, httptest.NewRequest("GET", "/runtime-metrics", nil))
		if len(records) > 0 {
			require.Equal(t, 503, out.Code)
			require.NotContains(t, out.Body.String(), "customer-supplied")
		} else {
			require.Equal(t, 200, out.Code)
			require.Contains(t, out.Body.String(), `cyberfield_runtime_operations{intent="apply",status="running"} 0`)
			require.Contains(t, out.Body.String(), `cyberfield_runtime_oldest_age_seconds{intent="apply",status="blocked"} 0`)
		}
	}
}
