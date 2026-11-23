package credentials

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

// ServiceProfile is one workload's fixed identity and permissions. The operator
// chooses a profile by name and a campaign; identity and scopes are never
// taken from the command line, so a typo cannot widen a credential or change
// the string a B-board publisher has to match.
type ServiceProfile struct {
	Identity string
	Scopes   []string
}

var serviceProfiles = map[string]ServiceProfile{
	"detector": {Identity: "detector", Scopes: []string{"analysis:observations:read"}},
	"scorer":   {Identity: "scorer", Scopes: []string{"scoring:read", "scoring:adjustment:write"}},
}

// ErrUnknownProfile is returned for a name that is not a service profile.
var ErrUnknownProfile = errors.New("unknown service profile")

// ProfileNames lists the profiles that can be issued, sorted.
func ProfileNames() []string {
	names := make([]string, 0, len(serviceProfiles))
	for name := range serviceProfiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// IssueProfile issues a campaign-bound service credential for a profile on
// behalf of issuer, who must be an approved administrator: the same rule as
// the administration page, so the credential stops working if that
// administrator is removed. The plaintext token is returned once.
func (s *Service) IssueProfile(ctx context.Context, issuer identity.Principal, campaignID, profile string, days int) (Token, string, error) {
	p, ok := serviceProfiles[profile]
	if !ok {
		return Token{}, "", fmt.Errorf("%w %q (want one of %v)", ErrUnknownProfile, profile, ProfileNames())
	}
	if campaignID == "" {
		return Token{}, "", fmt.Errorf("%w: a campaign is required", ErrInvalidRequest)
	}
	if days < 1 || days > 30 {
		return Token{}, "", fmt.Errorf("%w: days must be 1-30", ErrInvalidRequest)
	}
	return s.Issue(ctx, issuer, Token{
		Name:      fmt.Sprintf("%s-%s", p.Identity, campaignID),
		ExpiresAt: time.Now().Add(time.Duration(days) * 24 * time.Hour),
		Principal: identity.Principal{
			Kind:      identity.Service,
			SubjectID: p.Identity,
			Scopes:    append([]string(nil), p.Scopes...),
			Bounds:    identity.Bounds{CampaignID: campaignID},
		},
	})
}
