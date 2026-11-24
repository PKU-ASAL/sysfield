package main

import (
	"context"
	"net/http"
	"sync"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/auditheaders"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// Access audit. The reverse proxy in front writes one audit line per request, from headers the serving process
// states (package auditheaders). Observation reads are served here, not by the API, so without this a third of the
// /v1 lines of a real competition had no caller and only the coarse route. The handlers authenticate themselves, so
// they note the caller here and the wrapper reads it when the first byte is written.
type auditCaller struct {
	mu sync.Mutex
	p  identity.Principal
}

type auditCallerKey struct{}

// withAudit wraps the mux. The caller of a request that never authenticates stays empty: only the route is stated.
func withAudit(mux http.Handler) http.Handler {
	audited := auditheaders.Wrap(mux, func(r *http.Request) identity.Principal {
		if c, ok := r.Context().Value(auditCallerKey{}).(*auditCaller); ok {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.p
		}
		return identity.Principal{}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		audited.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), auditCallerKey{}, &auditCaller{})))
	})
}

// noteCaller tells the audit wrapper who the request belongs to, as soon as the handler has authenticated it, so a
// request that is refused afterwards still names the caller that asked.
func noteCaller(r *http.Request, p identity.Principal) {
	if c, ok := r.Context().Value(auditCallerKey{}).(*auditCaller); ok {
		c.mu.Lock()
		c.p = p
		c.mu.Unlock()
	}
}
