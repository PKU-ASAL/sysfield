// Package auditheaders is how a process that knows who a request belongs to tells the outermost reverse proxy,
// which alone knows the real client address and writes the single audit line (docs/guides/deploy.md, "Web 访问审计").
// The caller is handed over as response headers: the kind of caller, its campaign, team and subject, and the
// matched route *template*. They never carry path values, query strings, bodies, tokens or flags. The proxy hides
// them from the browser. The API and the gateway both serve /v1 routes behind the same proxy, so both use this.
package auditheaders

import (
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

const (
	KindHeader     = "X-Sysfield-Audit-Kind"
	CampaignHeader = "X-Sysfield-Audit-Campaign"
	TeamHeader     = "X-Sysfield-Audit-Team"
	SubjectHeader  = "X-Sysfield-Audit-Subject"
	RouteHeader    = "X-Sysfield-Audit-Route"
	ValueLimit     = 128
)

// Wrap wraps next, which must be the ServeMux: the mux records the matched pattern on the request it is given.
// principal is read when the first byte of the response is written, so a handler that authenticates itself can
// tell the wrapper who the caller is before it writes; a zero Principal states no caller (only the route).
func Wrap(next http.Handler, principal func(*http.Request) identity.Principal) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&writer{ResponseWriter: w, request: r, principal: principal}, r)
	})
}

type writer struct {
	http.ResponseWriter
	request   *http.Request
	principal func(*http.Request) identity.Principal
	stamped   bool
}

func (a *writer) stamp() {
	if a.stamped {
		return
	}
	a.stamped = true
	h := a.Header()
	p := a.principal(a.request)
	if p.Kind != "" {
		campaign := firstNonEmpty(p.CampaignID, p.ScopeCampaignID, p.Bounds.CampaignID)
		team := firstNonEmpty(p.TeamID, p.ScopeTeamID, p.Bounds.TeamID)
		SetIdentity(h, KindOf(p, team), campaign, team, p.SubjectID)
	}
	SetValue(h, RouteHeader, a.request.Pattern)
}

func (a *writer) WriteHeader(code int) {
	a.stamp()
	a.ResponseWriter.WriteHeader(code)
}

func (a *writer) Write(b []byte) (int, error) {
	a.stamp()
	return a.ResponseWriter.Write(b)
}

func (a *writer) Flush() {
	a.stamp()
	if f, ok := a.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.NewResponseController reach the real writer (hijack, deadlines, flush).
func (a *writer) Unwrap() http.ResponseWriter { return a.ResponseWriter }

// KindOf names the kind of caller for the audit line.
func KindOf(p identity.Principal, team string) string {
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

// SetIdentity states the caller. A value already set is kept: a team login runs before any principal exists and
// states the identity it has just verified, and a proxied upstream may already have stated it.
func SetIdentity(h http.Header, kind, campaign, team, subject string) {
	SetValue(h, KindHeader, kind)
	SetValue(h, CampaignHeader, campaign)
	SetValue(h, TeamHeader, team)
	SetValue(h, SubjectHeader, subject)
}

func SetValue(h http.Header, name, value string) {
	if value == "" || h.Get(name) != "" {
		return
	}
	h.Set(name, Safe(value))
}

// Safe keeps a value on one header line and bounded in size.
func Safe(value string) string {
	var b strings.Builder
	for i := 0; i < len(value) && b.Len() < ValueLimit; i++ {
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
