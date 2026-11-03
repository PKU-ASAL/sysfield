// Package enrollment defines application contracts shared by protocol and persistence adapters.
package enrollment

import (
	"context"
	"time"
)

type Enrollment struct {
	CampaignID, TeamID, TokenHash string
	IssuedAt, ExpiresAt           time.Time
}

type Session struct {
	CampaignID, TeamID string
	ExpiresAt          time.Time
}

type Reader interface {
	Session(context.Context, string) (Session, error)
}

// Writer owns mutations; readers cannot accidentally issue them.
type Writer interface {
	IssueTeamToken(context.Context, string, string, string, time.Time) (Enrollment, error)
	IssueTeamTokenIfMissing(context.Context, string, string, string, time.Time) (Enrollment, bool, error)
	RevokeTeamToken(context.Context, string, string) error
	RedeemTeamToken(context.Context, string, string) (Enrollment, error)
	RevokeSession(context.Context, string) error
	RevokeTeamSessions(context.Context, string, string) error
}

// Store combines the contracts required by the HTTP service.
type Store interface {
	Reader
	Writer
}
