// Package browserauth defines application contracts shared by protocol and persistence adapters.
package browserauth

import (
	"context"
	"encoding/json"
	"time"
)

type User struct {
	PasswordAccount bool   `json:"-"`
	ID              string `json:"id"`
	StudentID       string `json:"student_id,omitempty"`
	Name            string `json:"name"`
	Email           string `json:"email"`
	Role            string `json:"role"`
	Status          string `json:"status"`
}

type Membership struct {
	CampaignID        string `json:"campaign_id"`
	CampaignName      string `json:"campaign_name"`
	TeamID            string `json:"team_id"`
	TeamName          string `json:"team_name"`
	State             string `json:"state"`
	WaitingForPairing bool   `json:"waiting_for_pairing"`
}

type CampaignParticipation struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	State             string `json:"state"`
	Joined            bool   `json:"joined"`
	AssignmentCount   int    `json:"assignment_count"`
	Mode              string `json:"mode"`
	WaitingForPairing bool   `json:"waiting_for_pairing"`
}

type Flow struct {
	StateHash, BrowserHash, Verifier, Nonce, ReturnTo string
	ExpiresAt                                         time.Time
}

type Session struct {
	ScopeCampaignID, ScopeTeamID string
	SourceCredential             string `json:"-"`
	TokenHash                    string
	User                         User
	CampaignID, TeamID           string
	Mode                         string
	ExpiresAt                    time.Time
}

// SessionReader exposes browser identity and team memberships without writes.
type SessionReader interface {
	Session(context.Context, string) (Session, error)
	Memberships(context.Context, string) ([]Membership, error)
}

type SessionWriter interface {
	SaveSession(context.Context, Session) error
	DeleteSession(context.Context, string) error
	SelectMembership(context.Context, string, string, string) error
}

type Sessions interface {
	SessionReader
	SessionWriter
}

// OAuthStore includes the one-use flow and login mutations in addition to sessions.
type OAuthStore interface {
	Sessions
	SaveFlow(context.Context, Flow) error
	ConsumeFlow(context.Context, string, string) (Flow, error)
	LoginUser(context.Context, string, string, string, string, string, json.RawMessage, string) (User, error)
	FindAccessCampaign(context.Context, string) (string, error)
	AllowJoinAttempt(context.Context, string) (bool, error)
}

type LocalCredentials interface {
	Login(context.Context, string, string) (User, error)
	ChangePassword(context.Context, string, string, string) error
}

// AllowsMembership checks immutable login scope, not the selected campaign.
func (s Session) AllowsMembership(campaign, team string) bool {
	return (s.ScopeCampaignID == "" || s.ScopeCampaignID == campaign) && (s.ScopeTeamID == "" || s.ScopeTeamID == team)
}
