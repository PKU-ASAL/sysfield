package httpapi

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"mime"
	"net/http"
	"sort"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

func (s *Server) handleTeamJoin(w http.ResponseWriter, r *http.Request) {
	if s.authOrigin() == "" || r.Header.Get("Origin") != s.authOrigin() {
		writeError(w, 403, errors.New("invalid login origin"))
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, errors.New("JSON required"))
		return
	}

	if s.budget != nil && !s.budget.allow("team-login:"+requestPeer(r), 1000, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, errors.New("login request limit exceeded"))
		return
	}
	if s.enrollment == nil {
		writeError(w, 503, userError("队伍登录尚未配置"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || len(req.Token) < 20 {
		writeError(w, 400, userError("请输入有效的队伍登录 Token"))
		return
	}
	// The token is already a high-entropy opaque secret; only its hash crosses the storage boundary.
	hash := opaqueHash(req.Token)
	session := randomOpaque()
	joined, err := s.enrollment.RedeemTeamToken(r.Context(), hash, opaqueHash(session))
	if err != nil {
		if errors.Is(err, enrollment.ErrCampaignNotOpen) {
			writeError(w, 409, userError("比赛尚未开赛，请等待管理员开赛"))
		} else if errors.Is(err, query.ErrNotFound) {
			writeError(w, 401, userError("Token 无效、已撤销或已过期"))
		} else {
			writeError(w, 503, userError("队伍登录暂不可用"))
		}
		return
	}
	s.setAuthCookie(w, sessionCookie, session, max(0, int(time.Until(joined.ExpiresAt).Seconds())))
	w.Header().Set("X-Sysfield-Audit-Campaign", joined.CampaignID)
	w.Header().Set("X-Sysfield-Audit-Team", joined.TeamID)
	writeJSON(w, 200, map[string]string{"campaign_id": joined.CampaignID, "team_id": joined.TeamID})
}

func (s *Server) activateInitialEnvironments(ctx context.Context, campaignID, teamID string, principal identity.Principal) error {
	if s.assignments == nil || s.activator == nil {
		return errors.New("environment activation unavailable")
	}
	assignments, err := s.assignments.ListAssignmentsForTeam(ctx, campaignID, teamID)
	if err != nil {
		return err
	}
	maxActive := 1
	if s.matches != nil {
		groups, err := s.matches.ListMatches(ctx, campaignID)
		if err != nil {
			return err
		}
		for _, group := range groups {
			if group.RedTeamID == teamID && group.MaxActiveEnvironments > maxActive {
				maxActive = group.MaxActiveEnvironments
			}
		}
	}
	type candidate struct {
		id      string
		ordinal int
	}
	var candidates []candidate
	activeCount := 0
	for _, row := range assignments {
		a := row.Assignment
		if a.RedTeamID != teamID {
			continue
		}
		if a.Active {
			activeCount++
		}
		// Explicit imports require a player selection, including on later logins.
		if row.Release.Available && !a.SuspendPending && !a.Active && !a.Retired && !a.AdminPaused && a.RuntimeIdentity == "" && a.Outcome == nil {
			candidates = append(candidates, candidate{a.ID, row.Ordinal})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].ordinal == candidates[j].ordinal {
			return candidates[i].id < candidates[j].id
		}
		return candidates[i].ordinal < candidates[j].ordinal
	})
	for _, next := range candidates {
		if activeCount >= maxActive {
			break
		}
		if err := s.activator.Activate(ctx, principal, next.id); err != nil {
			var locked *release.Locked
			if errors.As(err, &locked) {
				continue
			}
			return err
		}
		activeCount++
	}
	return nil
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (s *Server) validTeamWrite(r *http.Request, hash string) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return s.authOrigin() != "" && r.Header.Get("Origin") == s.authOrigin() && hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.csrfToken(hash)))
}
