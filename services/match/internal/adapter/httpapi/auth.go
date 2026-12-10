package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type contestantIdentity struct{ CampaignID, TeamID string }

func contestantFrom(ctx context.Context) contestantIdentity {
	p := authentication.Principal(ctx)
	return contestantIdentity{p.CampaignID, p.TeamID}
}
func (s *Server) requireAuthentication(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.budget != nil && !s.budget.allow("authentication", 10000, time.Now()) {
			w.Header().Set("Retry-After", "60")
			writeError(w, 429, errors.New("request limit exceeded"))
			return
		}
		p, err := s.authentication.Authenticate(r)
		if err != nil {
			writeSecurityError(w, err)
			return
		}
		if r.Method == "POST" && (strings.HasSuffix(r.URL.Path, "/submit") || r.URL.Path == "/v1/credentials" || r.URL.Path == "/v1/contestant/portal-package") {
			limit := 60
			if r.URL.Path == "/v1/credentials" || r.URL.Path == "/v1/contestant/portal-package" {
				limit = 10
			}
			key := "credentials:" + p.SubjectID
			if strings.HasSuffix(r.URL.Path, "/submit") {
				key = "submit:" + p.CampaignID + ":" + p.TeamID
			}
			if s.budget != nil && !s.budget.allow(key, limit, time.Now()) {
				w.Header().Set("Retry-After", "60")
				writeError(w, 429, errors.New("request limit exceeded"))
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(authentication.WithPrincipal(r.Context(), p)))
	})
}
func writeSecurityError(w http.ResponseWriter, err error) {
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, identity.ErrUnauthenticated):
		status = 401
	case errors.Is(err, identity.ErrForbidden), errors.Is(err, authentication.ErrCSRF):
		status = 403
	}
	if status == 503 {
		err = errors.New("authentication service unavailable")
	}
	writeError(w, status, err)
}
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requirePermission(authorization.PlatformManage, next)
}

// requireRuntimeReader admits administrators and campaign scoring services; the handler narrows a
// service to the reduced view and to assignments of its own campaign.
func (s *Server) requireRuntimeReader(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if p.Kind == identity.Service {
			if !slices.Contains(p.Scopes, authorization.ScoringRead) {
				writeSecurityError(w, identity.ErrForbidden)
				return
			}
			next(w, r)
			return
		}
		s.requireAdmin(next)(w, r)
	}
}

func isE2EOperator(p identity.Principal) bool {
	return p.Kind == identity.Service && p.SubjectID == "e2e-runner" && slices.Contains(p.Scopes, authorization.E2ERun)
}

func (s *Server) requireOperator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if p.IsAdmin() {
			next(w, r)
			return
		}
		if !isE2EOperator(p) {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		campaignID := r.PathValue("campaign_id")
		if campaignID != "" && !strings.HasPrefix(campaignID, "e2e-") {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		next(w, r)
	}
}
func (s *Server) requirePermission(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if action == authorization.PlatformManage && !p.IsAdmin() {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		if err := authorization.Check(p, action, authorization.Resource{}); err != nil {
			writeSecurityError(w, err)
			return
		}
		next(w, r)
	}
}
func (s *Server) requireContestant(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if p.CampaignID == "" || p.TeamID == "" || p.TokenID != "" {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		next(w, r)
	}
}

// requirePortal admits the contestant's browser session or a campaign+team
// scoped 选手端操作凭据 carrying action. A portal credential is bound to one
// team for the whole campaign, so handlers that act on an assignment still
// resolve and check that assignment's ownership themselves.
func (s *Server) requirePortal(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if p.TokenID == "" {
			if p.CampaignID == "" || p.TeamID == "" {
				writeSecurityError(w, identity.ErrForbidden)
				return
			}
			next(w, r)
			return
		}
		if err := authorization.Check(p, action, authorization.Resource{CampaignID: p.CampaignID, TeamID: p.TeamID}); err != nil {
			writeSecurityError(w, err)
			return
		}
		next(w, r)
	}
}

// requireFlagSubmitter accepts the finalized red browser seat or a scoped
// credential bound to the same assignment and generation.
func (s *Server) requireFlagSubmitter(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		row, err := s.assignments.GetAssignment(r.Context(), r.PathValue("assignment_id"))
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("assignment unavailable"))
			return
		}
		a := row.Assignment
		if a.Retired || a.RedTeamID == "" {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		if p.TokenID == "" {
			if p.CampaignID != a.CampaignID || p.TeamID != a.RedTeamID {
				writeSecurityError(w, identity.ErrForbidden)
				return
			}
			s.requireContestant(next)(w, r)
			return
		}
		if err := authorization.Check(p, authorization.FlagSubmit, authorization.Resource{CampaignID: a.CampaignID, TeamID: a.RedTeamID, AssignmentID: a.ID, Generation: a.Generation}); err != nil {
			writeSecurityError(w, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), assignmentRowKey{}, row)))
	}
}
func (s *Server) requireAssignment(action string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		row, err := s.assignments.GetAssignment(r.Context(), r.PathValue("assignment_id"))
		if err != nil {
			writeError(w, 404, errors.New("assignment unavailable"))
			return
		}
		a := row.Assignment
		analysis := authorization.CanAnalyzeObservations(authentication.Principal(r.Context()), a.CampaignID) && (action == authorization.ObservationsRead || action == authorization.ObservationsExport)
		if a.Retired && !authentication.Principal(r.Context()).IsAdmin() && !analysis {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		teamID := a.RedTeamID
		if action == authorization.ObservationsRead || action == authorization.ObservationsExport {
			teamID, err = s.matchObserverForAssignment(r.Context(), a)
			if err != nil {
				if errors.Is(err, identity.ErrForbidden) {
					writeSecurityError(w, err)
				} else {
					writeError(w, http.StatusServiceUnavailable, errors.New("Match observation authorization unavailable"))
				}
				return
			}
			if teamID == "" && !authentication.Principal(r.Context()).IsAdmin() && !analysis {
				writeSecurityError(w, identity.ErrForbidden)
				return
			}
		}
		if !analysis {
			if err = authorization.Check(authentication.Principal(r.Context()), action, authorization.Resource{CampaignID: a.CampaignID, TeamID: teamID, AssignmentID: a.ID, Generation: a.Generation}); err != nil {
				writeSecurityError(w, err)
				return
			}
		}
		if !authentication.Principal(r.Context()).IsAdmin() && !analysis {
			if err = row.Release.Check(); err != nil {
				releaseError(w, err)
				return
			}
		}
		if action == authorization.ObservationsRead || action == authorization.ObservationsExport {
			policy, err := s.assignmentVisibility(r, a.ScenarioRevisionID)
			if err != nil {
				writeError(w, 503, errors.New("visibility policy unavailable"))
				return
			}
			if policy.AdminOnlyObservation && !authentication.Principal(r.Context()).IsAdmin() && !analysis {
				writeSecurityError(w, identity.ErrForbidden)
				return
			}
		}
		next(w, r.WithContext(context.WithValue(r.Context(), assignmentRowKey{}, row)))
	}
}

type assignmentRowKey struct{}

func (s *Server) authorizedAssignment(r *http.Request) (assignmentquery.Assignment, error) {
	if row, ok := r.Context().Value(assignmentRowKey{}).(assignmentquery.Assignment); ok {
		return row, nil
	}
	return assignmentquery.Assignment{}, identity.ErrForbidden
}

// Browser campaign/scenario reads use the selected, freshly validated membership.
func (s *Server) requireCampaign(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if isE2EOperator(p) && strings.HasPrefix(r.PathValue("campaign_id"), "e2e-") {
			next(w, r)
			return
		}
		if p.TokenID != "" || !p.IsAdmin() && (p.CampaignID == "" || p.CampaignID != r.PathValue("campaign_id")) {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		next(w, r)
	}
}
func (s *Server) requireScenario(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p := authentication.Principal(r.Context())
		if p.Kind == identity.Service {
			if err := authorization.Check(p, authorization.ScenarioRead, identity.Bounds{}); err != nil {
				writeSecurityError(w, err)
				return
			}
			next(w, r)
			return
		}
		if p.IsAdmin() && p.TokenID == "" {
			next(w, r)
			return
		}
		if p.TokenID != "" || p.CampaignID == "" {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		c, err := s.campaigns.GetCampaignDetail(r.Context(), p.CampaignID)
		if err != nil {
			writeError(w, 503, errors.New("campaign unavailable"))
			return
		}
		for _, sc := range c.Scenarios {
			if sc.RevisionID != r.PathValue("revision_id") {
				continue
			}
			rows, err := s.assignments.ListAssignmentsForTeam(r.Context(), p.CampaignID, p.TeamID)
			if err != nil {
				writeError(w, 503, err)
				return
			}
			for _, row := range rows {
				if row.Assignment.ScenarioRevisionID == sc.RevisionID && row.Assignment.RedTeamID == p.TeamID && !row.Assignment.Retired {
					if err = row.Release.Check(); err != nil {
						releaseError(w, err)
						return
					}
					w.Header().Set("Cache-Control", "no-store")
					next(w, r)
					return
				}
			}
		}
		writeSecurityError(w, identity.ErrForbidden)
	}
}
