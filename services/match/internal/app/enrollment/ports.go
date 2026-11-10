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

// Store exchanges login credentials and revokes unified sessions.
type Store interface {
	RedeemTeamToken(context.Context, string, string) (Enrollment, error)
	RevokeTeamSessions(context.Context, string, string) error
}
