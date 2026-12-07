package reset

// Rejection preserves the existing error category while identifying the rule
// that rejected admission or approval. Codes are part of the browser API.
type Rejection struct {
	code    string
	message string
	cause   error
}

func (e *Rejection) Error() string       { return e.message }
func (e *Rejection) Unwrap() error       { return e.cause }
func (e *Rejection) UserMessage() string { return e.message }
func (e *Rejection) Code() string        { return e.code }

var (
	ErrNotStarted            = &Rejection{"reset_not_started", "比赛尚未开始，无法重置环境", ErrPolicy}
	ErrClosed                = &Rejection{"reset_closed", "比赛已结束，无法重置环境", ErrPolicy}
	ErrInactive              = &Rejection{"reset_inactive", "环境处于休眠状态，请先激活环境", ErrPolicy}
	ErrSuspending            = &Rejection{"reset_suspending", "环境正在停止，暂时无法重置", ErrPolicy}
	ErrRemoved               = &Rejection{"reset_removed", "赛题已移除，无法重置环境", ErrPolicy}
	ErrDisabled              = &Rejection{"reset_disabled", "比赛未开放选手重置申请", ErrPolicy}
	ErrQuotaExhausted        = &Rejection{"reset_quota_exhausted", "本环境的重置次数已用完", ErrPolicy}
	ErrCooldown              = &Rejection{"reset_cooldown", "重置冷却时间尚未结束", ErrPolicy}
	ErrAwaitingApproval      = &Rejection{"reset_awaiting_approval", "已有重置申请等待审批", ErrConflict}
	ErrPending               = &Rejection{"reset_pending", "已有重置申请等待执行", ErrConflict}
	ErrRunning               = &Rejection{"reset_running", "环境已在重置", ErrConflict}
	ErrPayloadChanged        = &Rejection{"reset_payload_changed", "重置申请内容与上次提交不一致", ErrConflict}
	ErrDecided               = &Rejection{"reset_decided", "重置申请已处理，不能再次审批", ErrConflict}
	ErrResidueNotNeeded      = &Rejection{"residue_not_needed", "该代环境没有未证明释放的残留，无需确认", ErrConflict}
	ErrResidueWrongWorker    = &Rejection{"residue_wrong_worker", "该代环境不在所指的 worker 上", ErrConflict}
	ErrResidueNoWaitingReset = &Rejection{"residue_no_waiting_reset", "没有正在等待该代清理的重置，无法确认残留", ErrConflict}
	ErrWorkerAnswering       = &Rejection{"residue_worker_answering", "该 worker 仍在应答且释放仍在正常重试，请等待清理；只有 worker 不可达、已停用，或释放连续返回“需要人工”时才能确认残留", ErrConflict}
	ErrNotAbandonable        = &Rejection{"reset_not_abandonable", "只有正在清理旧代的重置可以放弃等待", ErrConflict}
	ErrReasonRequired        = &Rejection{"reset_reason_required", "请填写重置原因", ErrInvalidRequest}
	ErrReasonTooLong         = &Rejection{"reset_reason_too_long", "重置原因过长", ErrInvalidRequest}
)
