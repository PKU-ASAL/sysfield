// Package admins defines application contracts shared by protocol and persistence adapters.
package admins

import (
	"context"
	"time"
)

type Invitation struct {
	StudentID  string     `json:"student_id"`
	InvitedBy  string     `json:"invited_by_user_id"`
	Status     string     `json:"status"`
	CreatedAt  time.Time  `json:"created_at"`
	AcceptedAt *time.Time `json:"accepted_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

type Reader interface {
	List(context.Context) ([]Invitation, error)
}

// Writer owns mutations; readers cannot accidentally issue them.
type Writer interface {
	Invite(context.Context, string, string) error
	Revoke(context.Context, string) error
}

// Store combines the contracts required by the HTTP service.
type Store interface {
	Reader
	Writer
}
