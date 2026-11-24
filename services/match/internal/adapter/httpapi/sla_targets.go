package httpapi

import (
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
)

// slaTargetsResult is the body of GET /v1/sla-targets.
type slaTargetsResult struct {
	Workers []slatargets.Worker `json:"workers"`
}

// handleSLATargets serves the SLA collector: for every worker, the environments it holds and the address of each of
// their nodes. A worker that could not be asked is listed with an error and does not fail the others. The route
// carries no scenario content, team or campaign data beyond the topology names the runtime already uses.
func (s *Server) handleSLATargets(w http.ResponseWriter, r *http.Request) {
	prefix := r.URL.Query().Get("prefix")
	if prefix == "" {
		prefix = "cf-"
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, slaTargetsResult{Workers: s.slaTargets.SLATargets(r.Context(), prefix)})
}
