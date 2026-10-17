package browserauth

import (
	"context"
	"errors"
	"time"
)

var ErrRegistration = errors.New("registration rejected")

type Registration interface {
	Register(context.Context, string, string, string) (User, error)
	IssueRegistrationInvite(context.Context, string, time.Time) (string, error)
}
