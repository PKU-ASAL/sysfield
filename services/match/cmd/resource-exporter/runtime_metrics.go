package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
)

// Served only on the existing internal exporter listener, independently of the
// Docker/Sysbox inventory scrape. A failed read must fail the scrape, not report
// an empty journal and clear a backlog alert.
func runtimeMetrics(store reconcile.RuntimeDiagnosticsReader) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		records, err := store.RuntimeDiagnostics(ctx)
		if err != nil {
			http.Error(w, "runtime diagnostics unavailable", http.StatusServiceUnavailable)
			return
		}
		intents := []string{"apply", "destroy", "suspend", "archive", "rebuild"}
		statuses := []string{"pending", "submitted", "running", "destroyed", "deleting", "failed", "apply_failed", "resupply", "blocked"}
		type group struct{ intent, status string }
		values := make(map[group]reconcile.RuntimeDiagnostic, len(intents)*len(statuses))
		for _, intent := range intents {
			for _, status := range statuses {
				values[group{intent, status}] = reconcile.RuntimeDiagnostic{}
			}
		}
		for _, record := range records {
			key := group{record.Intent, record.Status}
			if _, ok := values[key]; !ok {
				http.Error(w, "runtime diagnostics unsupported", http.StatusServiceUnavailable)
				return
			}
			values[key] = record
		}
		var out strings.Builder
		out.WriteString("# HELP cyberfield_runtime_operations Unresolved journal operations retaining topology ownership.\n# TYPE cyberfield_runtime_operations gauge\n")
		out.WriteString("# HELP cyberfield_runtime_oldest_age_seconds Age since creation of oldest unresolved operation; zero when empty.\n# TYPE cyberfield_runtime_oldest_age_seconds gauge\n")
		out.WriteString("# HELP cyberfield_runtime_error_operations Unresolved operations with a recorded diagnostic; includes provider pending.\n# TYPE cyberfield_runtime_error_operations gauge\n")
		out.WriteString("# HELP cyberfield_runtime_backoff_operations Unresolved operations waiting for retry deadline.\n# TYPE cyberfield_runtime_backoff_operations gauge\n")
		for _, intent := range intents {
			for _, status := range statuses {
				value := values[group{intent, status}]
				labels := fmt.Sprintf("intent=%q,status=%q", intent, status)
				fmt.Fprintf(&out, "cyberfield_runtime_operations{%s} %d\n", labels, value.Operations)
				fmt.Fprintf(&out, "cyberfield_runtime_oldest_age_seconds{%s} %g\n", labels, value.OldestAgeSeconds)
				fmt.Fprintf(&out, "cyberfield_runtime_error_operations{%s} %d\n", labels, value.ErrorOperations)
				fmt.Fprintf(&out, "cyberfield_runtime_backoff_operations{%s} %d\n", labels, value.BackoffOperations)
			}
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(out.String()))
	})
}
