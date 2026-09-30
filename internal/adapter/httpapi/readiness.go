package httpapi

import (
	"context"
	"net/http"
	"time"
)

// Liveness remains /health. Optional data-plane/telemetry dependencies do not
// determine control-plane readiness. Probe errors never expose credentials.
func (s *Server) handleReadiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	if s.readiness == nil || s.readiness(ctx) != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// The super-admin guard ensures a filtered service inventory cannot masquerade
// as an instance-wide maintenance operation. An unconfigured identity fails closed.
func (s *Server) handleInstance(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.instanceID == "" || s.runtimeID == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "instance identity is not configured"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"instance_id": s.instanceID, "runtime_id": s.runtimeID})
}
