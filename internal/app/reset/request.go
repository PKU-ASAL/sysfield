package reset

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"time"
)

type Request struct {
	ID, AssignmentID, IdempotencyKey, Status string
	OldGeneration, NewGeneration             *int
	Failure                                  string
	CreatedAt, UpdatedAt                     time.Time
}
type RequestStore interface {
	Begin(context.Context, string, string, identity.Principal, int) (Request, bool, error)
	Complete(context.Context, string, int, error) error
}
