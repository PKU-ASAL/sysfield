// Package authorization owns resource permissions, not transport authentication
// or campaign lifecycle rules. Callers supply resources read from trusted storage.
package authorization

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"slices"
	"strings"
)

const (
	FlagSubmit          = "flag:submit"
	EnvironmentRead     = "environment:read"
	ObservationsRead    = "observations:read"
	ObservationsExport  = "observations:export"
	AccessDownload      = "access:download"
	EnvironmentReset    = "environment:reset"
	EnvironmentActivate = "environment:activate"
	PortalRead          = "portal:read"
	ScenarioRead        = "scenario:read"
	SLATargetsRead      = "sla:targets:read"
	ScenarioPublish     = "scenario:publish"
	E2ERun              = "e2e:run"
	PlatformManage      = "platform:manage"
	CredentialsManage   = "credentials:manage"
	ScoringRead         = "scoring:read"
	ScoringWrite        = "scoring:adjustment:write"
)

// ContestantPortalScopes is the fixed permission set of a 选手端操作凭据. It is
// deliberately enumerated: the credential lets an Agent act as the team across
// all of its assignments, so a typo or an unknown scope must not widen it.
var ContestantPortalScopes = []string{
	PortalRead,
	EnvironmentRead,
	EnvironmentActivate,
	AccessDownload,
	EnvironmentReset,
	FlagSubmit,
}

// ValidContestantPortalScopes reports whether scopes is exactly the enumerated
// portal set, with no unknown or duplicate entries.
func ValidContestantPortalScopes(scopes []string) bool {
	if len(scopes) != len(ContestantPortalScopes) {
		return false
	}
	seen := make(map[string]bool, len(scopes))
	for _, scope := range scopes {
		if seen[scope] {
			return false
		}
		seen[scope] = true
	}
	for _, scope := range ContestantPortalScopes {
		if !seen[scope] {
			return false
		}
	}
	return true
}

type Resource = identity.Bounds

func Check(p identity.Principal, action string, r Resource) error {
	if p.SubjectID == "" {
		return identity.ErrUnauthenticated
	}
	if p.Kind != identity.User && p.Kind != identity.Team && p.Kind != identity.Service {
		return identity.ErrForbidden
	}
	if p.ScopeCampaignID != "" && p.ScopeCampaignID != r.CampaignID || p.ScopeTeamID != "" && p.ScopeTeamID != r.TeamID {
		return identity.ErrForbidden
	}
	if p.Kind == identity.Service {
		if p.TokenID == "" || !slices.Contains(p.Scopes, action) {
			return identity.ErrForbidden
		}
		if action == E2ERun && (p.SubjectID != "e2e-runner" || !strings.HasPrefix(r.CampaignID, "e2e-")) {
			return identity.ErrForbidden
		}
		b := p.Bounds
		if b.CampaignID != "" && b.CampaignID != r.CampaignID || b.TeamID != "" && b.TeamID != r.TeamID || b.AssignmentID != "" && b.AssignmentID != r.AssignmentID || b.AssignmentID != "" && b.Generation != r.Generation {
			return identity.ErrForbidden
		}
		return nil
	}
	if p.TokenID != "" {
		b := p.Bounds
		if !slices.Contains(p.Scopes, action) || b.CampaignID != "" && b.CampaignID != r.CampaignID || b.TeamID != "" && b.TeamID != r.TeamID || b.AssignmentID != "" && b.AssignmentID != r.AssignmentID || b.AssignmentID != "" && b.Generation != r.Generation {
			return identity.ErrForbidden
		}
	}
	if p.IsAdmin() {
		return nil
	}
	if action != FlagSubmit && action != EnvironmentRead && action != ObservationsRead && action != ObservationsExport && action != AccessDownload && action != CredentialsManage && action != PortalRead && action != EnvironmentActivate && action != EnvironmentReset {
		return identity.ErrForbidden
	}
	if p.CampaignID == "" || p.TeamID == "" || p.CampaignID != r.CampaignID || p.TeamID != r.TeamID {
		return identity.ErrForbidden
	}
	return nil
}

// CanAnalyzeObservations recognizes explicitly delegated, campaign-wide
// analysis. It does not authorize any mutations or ordinary environment reads.
func CanAnalyzeObservations(p identity.Principal, campaignID string) bool {
	return campaignID != "" && p.Kind == identity.Service && p.SubjectID != "" && p.TokenID != "" &&
		p.Bounds.CampaignID == campaignID && p.Bounds.TeamID == "" && p.Bounds.AssignmentID == "" && p.Bounds.Generation == 0 &&
		slices.Contains(p.Scopes, "analysis:observations:read") && Check(p, "analysis:observations:read", Resource{CampaignID: campaignID}) == nil
}

// CanReadScoring recognizes the campaign-wide scoring service: it may read the B leaderboard targets,
// snapshot and the runtime summary of its own campaign and nothing else. It cannot write; publishing is
// the separate scoring:adjustment:write scope. A team-bound credential never qualifies.
func CanReadScoring(p identity.Principal, campaignID string) bool {
	return campaignID != "" && p.Kind == identity.Service && p.SubjectID != "" && p.TokenID != "" &&
		p.Bounds.CampaignID == campaignID && p.Bounds.TeamID == "" && p.Bounds.AssignmentID == "" && p.Bounds.Generation == 0 &&
		slices.Contains(p.Scopes, ScoringRead) && Check(p, ScoringRead, Resource{CampaignID: campaignID}) == nil
}

// CanReadBScoreTargets decides who lists scoring targets. Administrators with a browser session and the
// campaign scoring service see all of them; a service bound to one blue seat sees that seat's targets and
// the seat is returned. A campaign-wide write or analysis credential does not read targets.
func CanReadBScoreTargets(p identity.Principal, campaignID string) (bool, string) {
	if p.IsAdmin() && p.TokenID == "" {
		return true, ""
	}
	if CanReadScoring(p, campaignID) {
		return true, ""
	}
	if p.Kind == identity.Service && p.Bounds.TeamID != "" && p.Bounds.CampaignID == campaignID &&
		p.Bounds.AssignmentID == "" && p.Bounds.Generation == 0 &&
		Check(p, ScoringWrite, identity.Bounds{CampaignID: campaignID, TeamID: p.Bounds.TeamID}) == nil {
		return true, p.Bounds.TeamID
	}
	return false, ""
}

// CanReadBScoreSnapshot decides who reads the B leaderboard snapshot of a campaign: an administrator
// session, a participant's team session for its own campaign, or the campaign scoring service.
func CanReadBScoreSnapshot(p identity.Principal, campaignID string) bool {
	if campaignID == "" {
		return false
	}
	return p.IsAdmin() && p.TokenID == "" || p.TokenID == "" && p.CampaignID == campaignID && p.TeamID != "" ||
		p.TokenID != "" && p.CampaignID == campaignID && p.TeamID != "" && slices.Contains(p.Scopes, PortalRead) ||
		CanReadScoring(p, campaignID)
}

// CanReadRuntime decides who reads an environment's runtime record: administrators in full, the campaign
// scoring service only the reduced view and only for assignments of its own campaign.
func CanReadRuntime(p identity.Principal, campaignID string) bool {
	return p.IsAdmin() && p.TokenID == "" || CanReadScoring(p, campaignID)
}
