package identity

import "strings"

// ValidateServiceCredential defines the delegable service permissions. Reserved
// internal identities and future scopes are deliberately not API credentials.
// Callers must obtain role and campaign existence from trusted storage.
func ValidateServiceCredential(role, subject string, bounds Bounds, scopes []string) error {
	if role != "admin" && role != "super_admin" {
		return ErrForbidden
	}
	if bounds.CampaignID == "" && role != "super_admin" {
		return ErrForbidden
	}
	if subject == "" || subject != strings.TrimSpace(subject) || len(subject) > 80 || len(scopes) == 0 {
		return ErrForbidden
	}
	if bounds.AssignmentID != "" || bounds.Generation != 0 {
		return ErrForbidden
	}
	if bounds.TeamID != "" && (bounds.CampaignID == "" || len(scopes) != 1 || scopes[0] != "scoring:adjustment:write") {
		return ErrForbidden
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		if seen[scope] {
			return ErrForbidden
		}
		seen[scope] = true
		switch scope {
		case "analysis:observations:read", "scoring:adjustment:write", "scoring:read":
			if bounds.CampaignID == "" {
				return ErrForbidden
			}
		case "scenario:read", "scenario:publish":
			// These existing operations are not all campaign-scoped yet. A bounded
			// credential can only use handlers which supply a trusted campaign bound.
			if subject == "e2e-runner" && scope == "scenario:read" {
				return ErrForbidden
			}
		case "e2e:run":
			if subject != "e2e-runner" || bounds.CampaignID != "" {
				return ErrForbidden
			}
		default:
			return ErrForbidden
		}
	}
	return nil
}
