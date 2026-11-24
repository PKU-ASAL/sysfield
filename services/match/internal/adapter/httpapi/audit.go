package httpapi

import (
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/auditheaders"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// Access audit. The API states who a request belongs to as response headers for the outermost reverse proxy to
// write the single audit line; the header logic is shared with the gateway (package auditheaders).
const (
	auditKindHeader     = auditheaders.KindHeader
	auditCampaignHeader = auditheaders.CampaignHeader
	auditTeamHeader     = auditheaders.TeamHeader
	auditSubjectHeader  = auditheaders.SubjectHeader
	auditRouteHeader    = auditheaders.RouteHeader
	auditValueLimit     = auditheaders.ValueLimit
)

// authenticated mounts the API mux behind authentication and audits at the one point where both the
// principal (set by authentication on its own copy of the request) and the matched route template
// (set by this inner mux on the request it is given) are known. Wrapping the outer mux instead would
// see neither: it would report the coarse "/v1/" pattern and no caller.
func (s *Server) authenticated(api http.Handler) http.Handler {
	return s.requireAuthentication(auditHeaders(api))
}

// auditHeaders wraps next, which must be the ServeMux. The principal is already in the request's context when
// authentication runs in front of it.
func auditHeaders(next http.Handler) http.Handler {
	return auditheaders.Wrap(next, func(r *http.Request) identity.Principal { return authentication.Principal(r.Context()) })
}

func auditKind(p identity.Principal, team string) string { return auditheaders.KindOf(p, team) }

func setAuditIdentity(h http.Header, kind, campaign, team, subject string) {
	auditheaders.SetIdentity(h, kind, campaign, team, subject)
}

func setAuditValue(h http.Header, name, value string) { auditheaders.SetValue(h, name, value) }

func auditSafe(value string) string { return auditheaders.Safe(value) }

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
