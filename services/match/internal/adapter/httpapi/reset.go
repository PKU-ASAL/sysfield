package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	appreset "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"strconv"
)

func resetError(w http.ResponseWriter, err error) {
	if releaseError(w, err) {
		return
	}
	var rejection *appreset.Rejection
	if errors.As(err, &rejection) {
		status := http.StatusConflict
		if errors.Is(err, appreset.ErrInvalidRequest) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]string{"error": rejection.UserMessage(), "code": rejection.Code()})
		return
	}
	switch {
	case errors.Is(err, identity.ErrUnauthenticated), errors.Is(err, identity.ErrForbidden):
		writeSecurityError(w, err)
	case errors.Is(err, appreset.ErrInvalidRequest), errors.Is(err, appreset.ErrPlacementInvalid):
		writeError(w, 400, err)
	case errors.Is(err, appreset.ErrPlacementForbidden):
		writeError(w, 403, err)
	case errors.Is(err, appreset.ErrNotFound):
		writeError(w, 404, err)
	case errors.Is(err, appreset.ErrConflict), errors.Is(err, appreset.ErrPolicy):
		writeError(w, 409, err)
	default:
		writeError(w, 503, errors.New("reset service unavailable"))
	}
}
func (s *Server) handleResetAssignment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason    string              `json:"reason"`
		Placement *appreset.Placement `json:"placement"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, appreset.ErrInvalidRequest)
		return
	}
	var place appreset.Placement
	if in.Placement != nil {
		place = *in.Placement
	}
	result, err := s.resetter.Submit(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"), r.Header.Get("Idempotency-Key"), in.Reason, place)
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 202, resetResponse(result))
}
func (s *Server) handleGetReset(w http.ResponseWriter, r *http.Request) {
	result, err := s.resetter.GetRequest(r.Context(), authentication.Principal(r.Context()), r.PathValue("request_id"))
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, resetResponse(result))
}
func (s *Server) handleApproveReset(w http.ResponseWriter, r *http.Request) {
	s.decideReset(w, r, true)
}
func (s *Server) handleRejectReset(w http.ResponseWriter, r *http.Request) {
	s.decideReset(w, r, false)
}
func (s *Server) handleAbandonReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, appreset.ErrInvalidRequest)
		return
	}
	result, err := s.resetter.AbandonRequest(r.Context(), authentication.Principal(r.Context()), r.PathValue("request_id"), in.Reason)
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, resetResponse(result))
}
func (s *Server) decideReset(w http.ResponseWriter, r *http.Request, approve bool) {
	result, err := s.resetter.DecideRequest(r.Context(), authentication.Principal(r.Context()), r.PathValue("request_id"), approve)
	if err != nil {
		resetError(w, err)
		return
	}
	writeJSON(w, 200, resetResponse(result))
}

func (s *Server) handleListReset(w http.ResponseWriter, r *http.Request) {
	rows, err := s.resetter.ListRequests(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"))
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	for i := range rows {
		rows[i] = resetResponse(rows[i])
	}
	writeJSON(w, 200, map[string]any{"requests": rows})
}

// Persisted diagnostics from older releases remain in the database; only known
// public summaries are returned to the browser.
func resetResponse(r appreset.Request) appreset.Request {
	if r.Failure == "" {
		return r
	}
	for _, rejection := range []*appreset.Rejection{
		appreset.ErrNotStarted, appreset.ErrClosed, appreset.ErrInactive, appreset.ErrSuspending,
		appreset.ErrRemoved, appreset.ErrDisabled, appreset.ErrQuotaExhausted, appreset.ErrCooldown,
		appreset.ErrAwaitingApproval, appreset.ErrPending, appreset.ErrRunning,
		appreset.ErrPayloadChanged, appreset.ErrDecided, appreset.ErrReasonRequired, appreset.ErrReasonTooLong,
	} {
		if r.Failure == rejection.UserMessage() {
			return r
		}
	}
	switch r.Failure {
	case "赛题发布策略已关闭访问", "比赛已结束，重置未完成", "申请人已失去重置权限", "环境已休眠，重置申请已取消", "环境已更新，本次重置未执行", "重置进度校验失败", "新环境启动失败", "清理期间环境已更新，重置未完成":
	default:
		r.Failure = "重置失败"
	}
	return r
}

// handleAcknowledgeResidue lets an administrator say that an older generation may still exist on a worker that
// cannot be reached, so the reset waiting on it can continue. It never marks anything released.
func (s *Server) handleAcknowledgeResidue(w http.ResponseWriter, r *http.Request) {
	generation, err := strconv.Atoi(r.PathValue("generation"))
	if err != nil || generation < 0 {
		writeError(w, 400, appreset.ErrInvalidRequest)
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, appreset.ErrInvalidRequest)
		return
	}
	if err := s.resetter.AcknowledgeResidue(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"), generation, in.Reason); err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"assignment_id": r.PathValue("assignment_id"), "generation": generation, "acknowledged": true, "released": false})
}
