package main

import (
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

const grafanaMatchCookie = "sysfield_grafana_match"

// handleGrafana is the only public Grafana entry. It strips caller-supplied
// auth-proxy headers and injects the already authenticated sysfield subject.
func (h *handler) handleGrafana(w http.ResponseWriter, r *http.Request) {
	if h.grafanaProxy == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("grafana proxy unavailable"))
		return
	}
	authRequest, err := h.grafanaAuthenticationRequest(r)
	if err != nil {
		status := http.StatusForbidden
		if errors.Is(err, errGrafanaMethod) {
			status = http.StatusMethodNotAllowed
		}
		writeError(w, status, err)
		return
	}
	p, err := h.auth.Authenticate(authRequest)
	if err != nil {
		status := http.StatusServiceUnavailable
		if errors.Is(err, identity.ErrUnauthenticated) {
			status = http.StatusUnauthorized
		}
		writeError(w, status, errors.New("grafana authentication failed"))
		return
	}
	noteCaller(r, p)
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
			Secure: strings.HasPrefix(h.auth.Origin, "https://"),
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
	trustedOrgID := strconv.FormatInt(orgID, 10)
	r.Header.Set("X-Grafana-Org-Id", trustedOrgID)
	r.Header.Del("X-Scope-OrgID")
	// Grafana also consults orgId in the URL. A stale/bookmarked orgId can
	// otherwise cause a redirect loop against the trusted organization header.
	// It must never select a different tenant than the authorized Match.
	query := r.URL.Query()
	if query.Has("orgId") {
		query.Set("orgId", trustedOrgID)
		r.URL.RawQuery = query.Encode()
	}
	if strings.HasPrefix(h.auth.Origin, "https://") {
		r.Header.Set("X-Forwarded-Proto", "https")
	} else {
		r.Header.Set("X-Forwarded-Proto", "http")
	}
	h.grafanaProxy.ServeHTTP(w, r)
}

var errGrafanaMethod = errors.New("Grafana proxy only supports reads and native query POSTs")

// Grafana is a separate native browser client: it cannot add sysfield's
// session-bound API CSRF header. Only these read-only/telemetry POSTs use a
// strict Origin + JSON + Fetch-Metadata CSRF boundary instead. Authentication,
// current Match membership, retirement and tenant checks still run every time.
// Arbitrary Grafana mutations never reach upstream.
func (h *handler) grafanaAuthenticationRequest(r *http.Request) (*http.Request, error) {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return r, nil
	}
	if r.Method != http.MethodPost || (r.URL.EscapedPath() != "/grafana/api/ds/query" && r.URL.EscapedPath() != "/grafana/api/frontend-metrics") {
		return nil, errGrafanaMethod
	}
	content, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	site := r.Header.Get("Sec-Fetch-Site")
	if h.auth.Origin == "" || r.Header.Get("Origin") != h.auth.Origin || err != nil || content != "application/json" || (site != "" && site != "same-origin") {
		return nil, authentication.ErrCSRF
	}
	// This clone is for credential lookup only. Proxy the original POST unchanged.
	authenticatedRead := r.Clone(r.Context())
	authenticatedRead.Method = http.MethodGet
	return authenticatedRead, nil
}

// grafanaOrganization derives the organization from the authenticated
// principal and the current Match binding. Browser supplied organization and
// tenant headers are never trusted. Grafana is admin-only; blue seats use
// the assignment-scoped observation APIs instead of a whole-tenant UI.
func (h *handler) grafanaOrganization(w http.ResponseWriter, r *http.Request, p identity.Principal) (string, bool) {
	if !p.IsAdmin() {
		writeError(w, http.StatusForbidden, errors.New("Grafana is restricted to platform administrators; use the observation workspace"))
		return "", false
	}
	selected := strings.TrimSpace(r.URL.Query().Get("match_id"))
	selectedCampaign := strings.TrimSpace(r.URL.Query().Get("campaign_id"))
	if selected == "" {
		if cookie, err := r.Cookie(grafanaMatchCookie); err == nil {
			selectedCampaign, selected, _ = strings.Cut(cookie.Value, ".")
		}
	}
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
