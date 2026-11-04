package dashboards

import (
	"sync"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
)

// TestInternalScoreboardBuildStandingsIsRaceFree 是并发写 map 崩溃的回归测试。
//
// 生产现场（2026-09-21）：两个选手端同时请求排行榜，InternalScoreboard.Standings
// 并发写共享的 s.ids 触发 Go 运行时
//
//	fatal error: concurrent map writes
//
// 进程以退出码 2 直接终止（fatal error 无法 recover）。该进程是单实例、被所有
// HTTP 请求共用，且当时未配 restart 策略，导致前端全站 502 持续数分钟。
//
// 本测试在修复前必须被 -race 判定为 DATA RACE 而失败，修复后必须通过。
func TestInternalScoreboardBuildStandingsIsRaceFree(t *testing.T) {
	s := &InternalScoreboard{ids: map[int]string{}}
	rows := []postgres.Standing{
		{TeamID: "cf-1:team-a", Score: 10},
		{TeamID: "cf-1:team-b", Score: 20},
		{TeamID: "cf-2:team-a", Score: 30},
	}

	const goroutines = 64
	var wg sync.WaitGroup
	wg.Add(goroutines)
	for i := 0; i < goroutines; i++ {
		go func() {
			defer wg.Done()
			if got := s.buildStandings(rows); len(got) != len(rows) {
				t.Errorf("buildStandings 返回 %d 条，期望 %d 条", len(got), len(rows))
			}
		}()
	}
	wg.Wait()
}
