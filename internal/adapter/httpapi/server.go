// Package httpapi serves the consumer contract declared in
// api/cyberfield.v1.yaml: the readiness overview, the per-assignment detail
// with its event timeline, and verify-flag. It is an adapter — it speaks HTTP
// and JSON over the standard library, and depends inward on the postgres read
// layer and the sysbox observer, never the other way around.
//
// Readiness is projected, not read: no table stores a phase column
// (enforced by tests/architecture/schema_test.go), so every phase in every
// response is derived from what the sysbox observer reports right now.
package httpapi

import (
	"context"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
)

// store is the read half of the database the handlers need. It is narrower
// than postgres.Reader on purpose: the handlers depend on these four methods
// only, so a test can substitute an in-memory fake without a database.
type store interface {
	ListAssignments(ctx context.Context, campaignID string) ([]postgres.AssignmentRow, error)
	GetAssignment(ctx context.Context, assignmentID string) (postgres.AssignmentRow, error)
	ListEvents(ctx context.Context, assignmentID string) ([]postgres.EventRow, error)
	ListCanaryCandidates(ctx context.Context) ([]canary.Candidate, error)
}

// observer reads one topology's current status, for phase projection. It is
// exactly the Observe half of reconcile.TopologyObserver; the HTTP layer never
// lists or mutates topologies, so it does not need the rest of that port.
type observer interface {
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)
}

// Server is the HTTP handler for the consumer contract. It holds no mutable
// state after construction, so a single instance may be shared across
// goroutines.
type Server struct {
	store     store
	observer  observer
	masterKey []byte
	mux       *http.ServeMux
}

// New assembles the consumer contract's handler. masterKey is the HMAC key
// verify-flag uses, the same []byte that generated the stored digests.
func New(s store, o observer, masterKey []byte) *Server {
	srv := &Server{store: s, observer: o, masterKey: masterKey}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", srv.handleHealth)
	mux.HandleFunc("GET /v1/campaigns/{campaign_id}/assignments", srv.handleListAssignments)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}", srv.handleGetAssignment)
	mux.HandleFunc("POST /v1/verify-flag", srv.handleVerifyFlag)

	// The contract declares these four operations but marks them pending
	// (x-cyberfield-status: pending). They are routed to an explicit 501 so a
	// consumer can tell "declared but not built" apart from "unknown path".
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/access", srv.handleNotImplemented)
	mux.HandleFunc("DELETE /v1/assignments/{assignment_id}/access", srv.handleNotImplemented)
	mux.HandleFunc("POST /v1/assignments/{assignment_id}/reset", srv.handleNotImplemented)
	mux.HandleFunc("GET /v1/assignments/{assignment_id}/observations", srv.handleNotImplemented)

	srv.mux = mux
	return srv
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}
