package main

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/pku-asal/cyberfield/internal/app/matches"
	"github.com/pku-asal/cyberfield/internal/core/identity"
)

const grafanaMatchCookie = "cyberfield_grafana_match"

// handleGrafana is the only public Grafana entry. It strips caller-supplied
// auth-proxy headers and injects the already authenticated CyberField subject.
func (h *handler) handleGrafana(w http.ResponseWriter, r *http.Request) {
	if h.grafanaProxy == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("grafana proxy unavailable"))
		return
	}
	p, err := h.auth.Authenticate(r)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, identity.ErrUnauthenticated) {
			status = http.StatusUnauthorized
		}
		writeError(w, status, errors.New("grafana authentication failed"))
		return
	}
	if p.SubjectID == "" || (p.Kind != identity.User && p.Kind != identity.Team) {
		writeError(w, http.StatusForbidden, errors.New("grafana identity is not a browser user"))
		return
	}
	org, ok := h.grafanaOrganization(w, r, p)
	if !ok {
		return
	}
	if r.URL.Query().Get("match_id") != "" {
		campaignID := p.CampaignID
		if campaignID == "" {
			campaignID = r.URL.Query().Get("campaign_id")
		}
		http.SetCookie(w, &http.Cookie{
			Name: grafanaMatchCookie, Value: campaignID + "." + org,
			Path: "/grafana/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
			Secure: r.Header.Get("X-Forwarded-Proto") == "https",
		})
	}
	r.Header.Del("X-WEBAUTH-USER")
	r.Header.Del("X-WEBAUTH-ORG")
	r.Header.Set("X-WEBAUTH-USER", p.SubjectID)
	r.Header.Del("X-Grafana-Org-Id")
	if h.grafanaAdmin == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("grafana organization provisioning unavailable"))
		return
	}
	orgID, err := h.grafanaAdmin.Ensure(r.Context(), org, org, p.SubjectID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("grafana organization provisioning unavailable"))
		return
	}
	r.Header.Set("X-Grafana-Org-Id", strconv.FormatInt(orgID, 10))
	h.grafanaProxy.ServeHTTP(w, r)
}

// grafanaOrganization derives the organization from the authenticated
// principal and the current Match binding. Browser supplied organization and
// tenant headers are never trusted. A team with multiple blue Matches must
// select one by id so that one Grafana session cannot silently mix tenants.
func (h *handler) grafanaOrganization(w http.ResponseWriter, r *http.Request, p identity.Principal) (string, bool) {
	selected := strings.TrimSpace(r.URL.Query().Get("match_id"))
	selectedCampaign := strings.TrimSpace(r.URL.Query().Get("campaign_id"))
	if selected == "" {
		if cookie, err := r.Cookie(grafanaMatchCookie); err == nil {
			selectedCampaign, selected, _ = strings.Cut(cookie.Value, ".")
		}
	}
	if p.IsAdmin() {
		if selected == "" {
			writeError(w, http.StatusForbidden, errors.New("grafana Match selection required"))
			return "", false
		}
		if h.matches == nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("grafana Match authorization unavailable"))
			return "", false
		}
		campaignID := p.CampaignID
		if campaignID == "" {
			campaignID = selectedCampaign
		}
		if campaignID == "" {
			writeError(w, http.StatusBadRequest, errors.New("grafana campaign selection required"))
			return "", false
		}
		groups, err := h.matches.ListMatches(r.Context(), campaignID)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, errors.New("grafana Match authorization unavailable"))
			return "", false
		}
		for _, group := range groups {
			if group.ID == selected {
				if !h.authorizeMatchVisibility(w, r, group.Environments, true) {
					return "", false
				}
				return selected, true
			}
		}
		writeError(w, http.StatusForbidden, errors.New("grafana Match is not authorized"))
		return "", false
	}
	if h.matches == nil || p.TeamID == "" || p.CampaignID == "" {
		writeError(w, http.StatusForbidden, errors.New("grafana Match authorization unavailable"))
		return "", false
	}
	if selectedCampaign != "" && selectedCampaign != p.CampaignID {
		writeError(w, http.StatusForbidden, errors.New("grafana campaign is not authorized"))
		return "", false
	}
	groups, err := h.matches.ListMatches(r.Context(), p.CampaignID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("grafana Match authorization unavailable"))
		return "", false
	}
	allowed := make(map[string]struct{})
	for _, group := range groups {
		if group.BlueTeamID == p.TeamID {
			if selected != "" && selected != group.ID {
				continue
			}
			if !h.authorizeMatchVisibility(w, r, group.Environments, false) {
				return "", false
			}

			allowed[group.ID] = struct{}{}
		}
	}
	if selected != "" {
		if _, ok := allowed[selected]; !ok {
			writeError(w, http.StatusForbidden, errors.New("grafana Match is not authorized"))
			return "", false
		}
		return selected, true
	}
	if len(allowed) != 1 {
		writeError(w, http.StatusForbidden, errors.New("grafana Match selection required"))
		return "", false
	}
	for id := range allowed {
		return id, true
	}
	return "", false
}

func (h *handler) authorizeMatchVisibility(w http.ResponseWriter, r *http.Request, envs []matches.Environment, admin bool) bool {
	if len(envs) == 0 {
		writeError(w, 403, errors.New("Match has no environments"))
		return false
	}
	for _, env := range envs {
		// Grafana grants the entire Match tenant, including retained history.
		// Skipping retired rows or adding a default LogQL filter cannot enforce
		// per-assignment access: the user can issue a different query.
		if env.Retired && !admin {
			writeError(w, 403, errors.New("此对局包含已移除环境，蓝队请通过观测工作区查看未移除环境"))
			return false
		}
		row, err := h.reader.GetAssignment(r.Context(), env.AssignmentID)
		if err != nil {
			writeError(w, 503, errors.New("assignment visibility unavailable"))
			return false
		}
		// Recheck the assignment in case retirement followed the Match read.
		if row.Assignment.Retired && !admin {
			writeError(w, 403, errors.New("此对局包含已移除环境，蓝队请通过观测工作区查看未移除环境"))
			return false
		}
		if !h.authorizeVisibility(w, r, row.Assignment.ScenarioRevisionID, admin) {
			return false
		}
	}
	return true
}
