// Package authorization owns resource permissions, not transport authentication
// or campaign lifecycle rules. Callers supply resources read from trusted storage.
package authorization

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"slices"
	"strings"
)

const (
	FlagSubmit         = "flag:submit"
	EnvironmentRead    = "environment:read"
	ObservationsRead   = "observations:read"
	ObservationsExport = "observations:export"
	AccessDownload     = "access:download"
	EnvironmentReset   = "environment:reset"
	ScenarioRead       = "scenario:read"
	ScenarioPublish    = "scenario:publish"
	E2ERun             = "e2e:run"
	PlatformManage     = "platform:manage"
	CredentialsManage  = "credentials:manage"
)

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
	if action != FlagSubmit && action != EnvironmentRead && action != ObservationsRead && action != ObservationsExport && action != AccessDownload && action != CredentialsManage {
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
