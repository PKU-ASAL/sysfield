package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func TestOptionalDiagnosticPrivacyKeepsDefaultAndAdminEvidence(t *testing.T) {
	raw := "open /home/operator/rootfs.ext4 pid=123 token=FAKE_TOKEN"
	conditions := []condition{{Type: "Ready", Status: "False", Reason: raw, Message: raw, FailedChecks: []string{raw}}}
	for _, tc := range []struct {
		name      string
		enabled   bool
		principal identity.Principal
		redact    bool
	}{
		{"Docker default", false, identity.Principal{Kind: identity.Team}, false},
		{"VM participant", true, identity.Principal{Kind: identity.Team}, true},
		{"VM administrator", true, identity.Principal{Kind: identity.User, Role: "admin"}, false},
		{"delegated token", true, identity.Principal{Kind: identity.User, Role: "admin", TokenID: "scoped-token"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{}
			if tc.enabled {
				s.inventory = &inventorySource{}
			}
			ctx := authentication.WithPrincipal(context.Background(), tc.principal)
			out := assignmentDetail{FailureMessage: &raw, Conditions: conditions, Events: []event{{Reason: raw, Message: raw, Conditions: conditions}}}
			s.protectAssignmentDiagnostics(ctx, &out)
			encoded, err := json.Marshal(out)
			require.NoError(t, err)
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/detail", nil).WithContext(ctx)
			s.writeAssignmentReadError(w, r, 502, errors.New(raw))
			if tc.redact {
				for _, secret := range []string{"/home/operator", "pid=123", "FAKE_TOKEN"} {
					require.NotContains(t, string(encoded), secret)
					require.NotContains(t, w.Body.String(), secret)
				}
			} else {
				require.Contains(t, string(encoded), "FAKE_TOKEN")
				require.NotContains(t, w.Body.String(), "FAKE_TOKEN")
				require.Contains(t, w.Body.String(), "服务暂不可用")
			}
			require.Equal(t, raw, conditions[0].Message)
			require.Equal(t, raw, conditions[0].FailedChecks[0])
		})
	}
}
