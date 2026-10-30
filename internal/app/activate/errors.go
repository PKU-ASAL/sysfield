package activate

type unavailableError struct{}

func (unavailableError) Error() string {
	return "activation requires an open campaign and a live assignment"
}
func (unavailableError) UserMessage() string {
	return "当前无法切换赛题，请刷新后重试或联系管理员"
}

var ErrUnavailable error = unavailableError{}

// Rejections retain the existing unavailable category while carrying public
// messages. Protocol adapters must not expose database diagnostics instead.
type rejection string

func (e rejection) Error() string       { return string(e) }
func (e rejection) UserMessage() string { return string(e) }
func (e rejection) Unwrap() error       { return ErrUnavailable }

var (
	ErrNotStarted = rejection("比赛尚未开始，无法切换赛题")
	ErrClosed     = rejection("比赛已结束，无法切换赛题")
	ErrArchived   = rejection("比赛已归档，无法切换赛题")
	ErrExpired    = rejection("比赛时间已结束，无法切换赛题")
	ErrResetting  = rejection("队伍有环境正在等待重置或重置中，请完成后再切换赛题")
	ErrPaused     = rejection("环境已被管理员暂停，请联系管理员恢复后再切换")
	ErrRetired    = rejection("该赛题环境已移除或归档，无法切换")
	ErrDestroyed  = rejection("该赛题环境已回收，无法激活，请联系管理员")
)
