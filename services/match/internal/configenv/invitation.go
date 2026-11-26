package configenv

import (
	"errors"
	"time"
)

// DefaultInvitationTTL is how long a team activation invitation stays valid when the deployment does not say.
// It is already capped by the campaign's close time; this only bounds the link itself.
const DefaultInvitationTTL = 72 * time.Hour

const (
	minInvitationTTL = time.Hour
	maxInvitationTTL = 30 * 24 * time.Hour
)

// InvitationTTL reads SYSFIELD_INVITATION_TTL, a Go duration such as "72h". Empty keeps DefaultInvitationTTL.
// A bare number, a negative value, or anything outside one hour to thirty days is refused: a link that dies
// sooner is a trap for the team that receives it, and the campaign close already bounds the long side.
func InvitationTTL(raw string) (time.Duration, error) {
	if raw == "" {
		return DefaultInvitationTTL, nil
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil || ttl < minInvitationTTL || ttl > maxInvitationTTL {
		return 0, errors.New("SYSFIELD_INVITATION_TTL must be a duration between 1h and 720h, such as 72h")
	}
	return ttl, nil
}
