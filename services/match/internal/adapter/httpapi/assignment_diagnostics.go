package httpapi

import (
	"context"
	"errors"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
)

// The optional inventory dependency is enabled by the VM feature flag.
// Preserve Docker-only defaults and the authenticated operator's diagnostics;
// raw provider text is never a participant-facing explanation in VM mode.
func (s *Server) hideProviderDiagnostics(ctx context.Context) bool {
	principal := authentication.Principal(ctx)
	return s.inventory != nil && !(principal.IsAdmin() && principal.TokenID == "")
}

func safeFailureMessage(message *string) *string {
	if message == nil || *message == "" {
		return message
	}
	safe := "Environment operation failed; contact the competition administrator."
	return &safe
}

func (s *Server) writeAssignmentReadError(w http.ResponseWriter, r *http.Request, status int, err error) {
	if status >= 500 && s.hideProviderDiagnostics(r.Context()) {
		err = errors.New("environment details unavailable; contact the competition administrator")
	}
	writeError(w, status, err)
}

func protectConditions(conditions []condition) []condition {
	if conditions == nil {
		return nil
	}
	out := append([]condition{}, conditions...)
	for i := range out {
		out[i].Reason = "environment_check"
		out[i].Message = "Environment check status: " + out[i].Status
		// Provider check names may include commands or host paths. Keep the
		// array shape and cardinality, not their raw diagnostic payload.
		out[i].FailedChecks = make([]string, len(out[i].FailedChecks))
		for j := range out[i].FailedChecks {
			out[i].FailedChecks[j] = "environment_check_failed"
		}
	}
	return out
}

func (s *Server) protectAssignmentDiagnostics(ctx context.Context, detail *assignmentDetail) {
	if !s.hideProviderDiagnostics(ctx) {
		return
	}
	detail.FailureMessage = safeFailureMessage(detail.FailureMessage)
	detail.Conditions = protectConditions(detail.Conditions)
	// Copy projections; never redact or mutate persisted operator evidence.
	detail.Events = append([]event{}, detail.Events...)
	for i := range detail.Events {
		detail.Events[i].Reason = "environment_transition"
		detail.Events[i].Message = "Environment state changed."
		detail.Events[i].Conditions = protectConditions(detail.Events[i].Conditions)
	}
}
