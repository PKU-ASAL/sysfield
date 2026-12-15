// Package identity describes callers without depending on HTTP or persistence.
package identity

import (
	"errors"
	"time"
)

type Kind string

const (
	User    Kind = "user"
	Team    Kind = "team"
	Service Kind = "service"
)

var ErrUnauthenticated = errors.New("authentication required")
var ErrForbidden = errors.New("permission denied")

type Bounds struct {
	CampaignID   string `json:"campaign_id,omitempty"`
	TeamID       string `json:"team_id,omitempty"`
	AssignmentID string `json:"assignment_id,omitempty"`
	Generation   int    `json:"generation,omitempty"`
}
type Principal struct {
	AuthMethod       string `json:"-"`
	Kind             Kind   `json:"kind"`
	ScopeCampaignID  string `json:"-"`
	ScopeTeamID      string `json:"-"`
	SourceCredential string `json:"-"`
	// SubjectID is the internal user UUID for User principals. Team and Service
	// principals use their scoped external identifier.
	SubjectID  string `json:"subject_id"`
	Role       string `json:"-"`
	CampaignID string `json:"-"`
	TeamID     string `json:"-"`
	TokenID    string `json:"-"`
	// TokenExpiresAt is the presenting credential's own expiry. It is not
	// persisted on the principal; token-to-token delegation uses it to cap a
	// child credential so it never outlives the credential that issued it.
	TokenExpiresAt time.Time `json:"-"`
	Scopes         []string  `json:"scopes,omitempty"`
	Bounds         Bounds    `json:"bounds"`
}

func (p Principal) IsAdmin() bool {
	return p.ScopeCampaignID == "" && p.ScopeTeamID == "" && p.Kind == User && (p.Role == "admin" || p.Role == "super_admin")
}
