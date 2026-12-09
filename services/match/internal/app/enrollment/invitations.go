package enrollment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"strings"
	"time"
)

var ErrInvitation = errors.New("邀请无效、已使用、已撤销或已过期")

type Invitation struct {
	CampaignID string    `json:"campaign_id"`
	TeamID     string    `json:"team_id"`
	Name       string    `json:"name"`
	ExpiresAt  time.Time `json:"expires_at"`
}
type InvitationStore interface {
	Invitation(context.Context, string) (Invitation, error)
	Activate(context.Context, string, string, string) (ActivationRecord, error)
	ResetInvitation(context.Context, string, string, string, string) (Invitation, error)
}

// ActivationRecord is the durable result of consuming an invitation. The
// store commits the team token and browser session together; raw credentials
// never cross into persistence.
type ActivationRecord struct {
	Invitation
	SessionExpiresAt time.Time
}

// Activated contains the two one-time credentials returned to the protocol
// adapter. BrowserSession is cookie-only; TeamToken is shown once as the
// team's reusable recovery/login credential.
type Activated struct {
	Invitation
	TeamToken        string
	BrowserSession   string
	SessionExpiresAt time.Time
}
type TeamInput struct{ CampaignID, Name, Email, InvitationHash, RequestKey, RequestDigest string }
type TeamResult struct {
	TeamID  string
	Created bool
}
type Invitations struct {
	Store      InvitationStore
	CreateTeam func(context.Context, TeamInput) (TeamResult, error)
}
type Created struct {
	CampaignID string `json:"campaign_id"`
	Name       string `json:"name"`
	TeamID     string `json:"team_id"`
	Invitation string `json:"invitation,omitempty"`
	Created    bool   `json:"created"`
}

func Digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
func secret(prefix string) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
func (s Invitations) Create(ctx context.Context, campaign, name, email, key string) (Created, error) {
	name = strings.TrimSpace(name)
	email = strings.TrimSpace(email)
	if name == "" || len(name) > 128 || len(key) < 8 || len(key) > 128 || len(email) > 254 {
		return Created{}, errors.New("队名或请求标识无效")
	}
	if email != "" {
		address, err := mail.ParseAddress(email)
		if err != nil || address.Address != email {
			return Created{}, errors.New("辅助邮箱格式无效")
		}
	}
	raw, err := secret("invite_")
	if err != nil {
		return Created{}, err
	}
	result, err := s.CreateTeam(ctx, TeamInput{CampaignID: campaign, Name: name, Email: email, InvitationHash: Digest(raw), RequestKey: key, RequestDigest: Digest(name + "\x00" + email)})
	if err != nil {
		return Created{}, err
	}
	out := Created{CampaignID: campaign, Name: name, TeamID: result.TeamID, Created: result.Created}
	if result.Created {
		out.Invitation = raw
	}
	return out, nil
}
func (s Invitations) Activate(ctx context.Context, invitation string) (Activated, error) {
	if len(invitation) != 50 || !strings.HasPrefix(invitation, "invite_") {
		return Activated{}, ErrInvitation
	}
	teamToken, err := secret("cf_team_")
	if err != nil {
		return Activated{}, err
	}
	browserSession, err := secret("")
	if err != nil {
		return Activated{}, err
	}
	record, err := s.Store.Activate(ctx, Digest(invitation), Digest(teamToken), Digest(browserSession))
	if err != nil {
		return Activated{}, err
	}
	return Activated{
		Invitation:       record.Invitation,
		TeamToken:        teamToken,
		BrowserSession:   browserSession,
		SessionExpiresAt: record.SessionExpiresAt,
	}, nil
}
func (s Invitations) Reset(ctx context.Context, campaign, team, actor string) (Invitation, string, error) {
	raw, err := secret("invite_")
	if err != nil {
		return Invitation{}, "", err
	}
	out, err := s.Store.ResetInvitation(ctx, campaign, team, Digest(raw), actor)
	if err != nil {
		return Invitation{}, "", err
	}
	return out, raw, nil
}
