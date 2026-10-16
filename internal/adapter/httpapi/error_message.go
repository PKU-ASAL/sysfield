package httpapi

import (
	"errors"
	"net/http"

	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/provision"
	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
)

// userError marks text authored for an API consumer, rather than diagnostics.
type userError string

func (e userError) Error() string       { return string(e) }
func (e userError) UserMessage() string { return string(e) }

func publicErrorMessage(status int, err error) string {
	var message interface{ UserMessage() string }
	if errors.As(err, &message) {
		return message.UserMessage()
	}
	for _, known := range []error{
		appaccess.ErrNotReady, appaccess.ErrWindowClosed, appaccess.ErrAddressExhausted,
		buildcampaign.ErrTeamLimit, buildcampaign.ErrInvalidCampaign, buildcampaign.ErrScenarioNotFound, buildcampaign.ErrScenariosFrozen,
		scenario.ErrInUse, scenario.ErrNotFound, scenario.ErrIncompleteBundle, provision.ErrNotPrepared,
		reset.ErrInvalidRequest, reset.ErrNotFound,
	} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	switch {
	case status == http.StatusUnauthorized:
		return "登录已过期，请重新登录"
	case status == http.StatusForbidden:
		return "没有访问权限"
	case status == http.StatusNotFound:
		return "找不到请求的内容"
	case status == http.StatusBadRequest:
		return "请求内容有误"
	case status == http.StatusTooManyRequests:
		return "请求过于频繁"
	case status >= 500:
		return "服务暂不可用"
	default:
		return "操作失败"
	}
}
