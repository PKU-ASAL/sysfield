package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
)

func TestErrorResponsesContainUserMessages(t *testing.T) {
	for _, tc := range []struct {
		status int
		err    error
		want   string
	}{
		{409, reset.ErrDisabled, "比赛未开放选手重置申请"},
		{409, reset.ErrQuotaExhausted, "本环境的重置次数已用完"},
		{409, buildcampaign.ErrTeamLimit, "队伍数量已达上限"},
		{409, userError("当前赛题环境尚未就绪"), "当前赛题环境尚未就绪"},
		{400, fmt.Errorf("diagnostic private: %w", buildcampaign.Invalid("比赛结束时间须晚于开始时间")), "比赛结束时间须晚于开始时间"},
		{400, errors.New("数据库密码错误：private"), "请求内容有误"},
		{400, errors.New("database password=private"), "请求内容有误"},
		{503, errors.New("database password=private"), "服务暂不可用"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			w := httptest.NewRecorder()
			writeError(w, tc.status, tc.err)
			var body struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Error != tc.want {
				t.Fatalf("got %q want %q", body.Error, tc.want)
			}
		})
	}
}
