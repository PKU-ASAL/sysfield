package dashboards

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"hash/fnv"
	"strings"
	"sync"
)

// InternalScoreboard adapts sysfield's immutable score ledger to the existing
type InternalScoreboard struct {
	store    *postgres.ScoringStore
	campaign string
	// mu 保护 ids。
	//
	// s 由 NewInternalScoreboard 创建一次后被所有 HTTP 请求共用。并发访问
	// 必须在锁内进行：Go 运行时的 map 不是并发安全的，未同步的并发写会触发
	// "fatal error: concurrent map writes" 直接终止进程（fatal error 无法被
	// recover，2026-09-21 曾因此导致前端全站 502）。
	mu  sync.RWMutex
	ids map[int]string
}

func NewInternalScoreboard(store *postgres.ScoringStore) *InternalScoreboard {
	return &InternalScoreboard{store: store, ids: map[int]string{}}
}
func accountID(team string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(team))
	return int(h.Sum32() & 0x7fffffff)
}
func (s *InternalScoreboard) Standings(ctx context.Context) ([]Standing, error) {
	all, err := s.store.AllStandings(ctx)
	if err != nil {
		return nil, err
	}
	return s.buildStandings(all), nil
}

// buildStandings 把账本行合并进 ids 索引并产出排行。
//
// 抽成不依赖 store 的独立方法，是为了让并发回归测试无需数据库即可运行
// （store 是具体类型 *postgres.ScoringStore，无法 fake）。
//
// 写 ids 的锁在本方法内部，而不是交给调用方——碰 map 的方法自己持锁，
// 回归测试直接调用本方法即可覆盖到加锁行为。
func (s *InternalScoreboard) buildStandings(all []postgres.Standing) []Standing {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Standing, 0, len(all))
	for _, x := range all {
		s.ids[accountID(x.TeamID)] = x.TeamID
		parts := strings.SplitN(x.TeamID, ":", 2)
		name := x.TeamID
		if len(parts) == 2 {
			name = "[" + parts[0] + "] " + parts[1]
		}
		out = append(out, Standing{AccountID: accountID(x.TeamID), Name: name, Score: x.Score, Pos: len(out) + 1})
	}
	return out
}
func (s *InternalScoreboard) TeamSolves(ctx context.Context, id int) ([]Solve, error) {
	s.mu.RLock()
	team := s.ids[id]
	s.mu.RUnlock()
	points, err := s.store.AllTeamHistory(ctx, team)
	if err != nil {
		return nil, err
	}
	out := make([]Solve, 0, len(points))
	for _, p := range points {
		out = append(out, Solve{Date: p.AwardedAt, Value: p.Score})
	}
	return out, nil
}
