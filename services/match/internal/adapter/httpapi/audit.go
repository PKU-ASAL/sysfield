package httpapi

import (
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// Access audit. Only this process knows who a request belongs to, and only the outermost reverse
// proxy knows the real client address, so the caller is handed to the proxy as response headers and
// the proxy writes the single audit line (docs/deployment.md, "Web 访问审计"). The headers carry the
// kind of caller, its campaign, team and subject, and the matched route *template*. They never carry
// path values, query strings, bodies, tokens or flags. The proxy hides them from the browser.
const (
	auditKindHeader     = "X-Sysfield-Audit-Kind"
	auditCampaignHeader = "X-Sysfield-Audit-Campaign"
	auditTeamHeader     = "X-Sysfield-Audit-Team"
	auditSubjectHeader  = "X-Sysfield-Audit-Subject"
	auditRouteHeader    = "X-Sysfield-Audit-Route"
	auditValueLimit     = 128
)

// authenticated mounts the API mux behind authentication and audits at the one point where both the
// principal (set by authentication on its own copy of the request) and the matched route template
// (set by this inner mux on the request it is given) are known. Wrapping the outer mux instead would
// see neither: it would report the coarse "/v1/" pattern and no caller.
func (s *Server) authenticated(api http.Handler) http.Handler {
	return s.requireAuthentication(auditHeaders(api))
}

// auditHeaders wraps next, which must be the ServeMux: the mux records the matched pattern on the
// request it is given, and the principal is already in that request's context when authentication
// runs in front of it.
func auditHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&auditWriter{ResponseWriter: w, request: r}, r)
	})
}

type auditWriter struct {
	http.ResponseWriter
	request *http.Request
	stamped bool
}

func (a *auditWriter) stamp() {
	if a.stamped {
		return
	}
	a.stamped = true
	h := a.Header()
	p := authentication.Principal(a.request.Context())
	if p.Kind != "" {
		campaign := firstNonEmpty(p.CampaignID, p.ScopeCampaignID, p.Bounds.CampaignID)
		team := firstNonEmpty(p.TeamID, p.ScopeTeamID, p.Bounds.TeamID)
		setAuditIdentity(h, auditKind(p, team), campaign, team, p.SubjectID)
	}
	setAuditValue(h, auditRouteHeader, a.request.Pattern)
}

func (a *auditWriter) WriteHeader(code int) {
	a.stamp()
	a.ResponseWriter.WriteHeader(code)
}

func (a *auditWriter) Write(b []byte) (int, error) {
	a.stamp()
	return a.ResponseWriter.Write(b)
}

func (a *auditWriter) Flush() {
	a.stamp()
	if f, ok := a.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.NewResponseController reach the real writer (hijack, deadlines, flush).
func (a *auditWriter) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func auditKind(p identity.Principal, team string) string {
	switch {
	case p.Kind == identity.Service:
		return "service"
	case p.IsAdmin():
		return "admin"
	case team != "":
		return "team"
	default:
		return "user"
	}
}

// setAuditIdentity states the caller. A value a handler already set is kept: the team login runs
// before any principal exists and states the identity it has just verified.
func setAuditIdentity(h http.Header, kind, campaign, team, subject string) {
	setAuditValue(h, auditKindHeader, kind)
	setAuditValue(h, auditCampaignHeader, campaign)
	setAuditValue(h, auditTeamHeader, team)
	setAuditValue(h, auditSubjectHeader, subject)
}

func setAuditValue(h http.Header, name, value string) {
	if value == "" || h.Get(name) != "" {
		return
	}
	h.Set(name, auditSafe(value))
}

// auditSafe keeps a value on one header line and bounded in size.
func auditSafe(value string) string {
	var b strings.Builder
	for i := 0; i < len(value) && b.Len() < auditValueLimit; i++ {
		if c := value[i]; c < 0x20 || c == 0x7f {
			b.WriteByte('?')
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
