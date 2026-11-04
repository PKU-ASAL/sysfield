package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	ec "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/environmentcontrol"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type fakeEnvironmentControl struct {
	calls int
	input ec.Request
}

func (f *fakeEnvironmentControl) Control(_ context.Context, in ec.Request, _ identity.Principal) (ec.Result, error) {
	f.calls++
	f.input = in
	return ec.Result{AssignmentID: in.AssignmentID, Operation: in.Operation, Accepted: true}, nil
}
func TestEnvironmentControlsAreAdminOnlyAndStrictlyDecoded(t *testing.T) {
	for _, op := range []string{"pause", "resume", "archive"} {
		f := &fakeEnvironmentControl{}
		s := &Server{environmentControl: f}
		handler := map[string]http.HandlerFunc{"pause": s.handlePauseEnvironment, "resume": s.handleResumeEnvironment, "archive": s.handleArchiveEnvironment}[op]
		for _, p := range []identity.Principal{{Kind: identity.Team, SubjectID: "red"}, {Kind: identity.User, SubjectID: "blue", Role: "contestant"}, {Kind: identity.User, SubjectID: "admin", Role: "admin"}} {
			r := httptest.NewRequest("POST", "/", strings.NewReader(`{"reason":"reclaim","expected_generation":0,"expected_version":2}`))
			r.SetPathValue("assignment_id", "target")
			r.Header.Set("Idempotency-Key", "only-this-env")
			r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
			w := httptest.NewRecorder()
			s.requireAdmin(handler)(w, r)
			if p.IsAdmin() {
				require.Equal(t, 202, w.Code)
				require.Equal(t, "target", f.input.AssignmentID)
				require.Equal(t, op, f.input.Operation)
			} else {
				require.Equal(t, 403, w.Code)
			}
		}
		require.Equal(t, 1, f.calls)
		for _, body := range []string{`{"reason":"missing version"}`, `{"reason":"x","expected_generation":0,"expected_version":2,"unknown":true}`, `{"reason":"x","expected_generation":0,"expected_version":2} {}`} {
			r := httptest.NewRequest("POST", "/", strings.NewReader(body))
			w := httptest.NewRecorder()
			handler(w, r)
			require.Equal(t, 400, w.Code)
		}
	}
}
