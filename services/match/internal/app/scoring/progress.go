package scoring

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"time"
)

// Ordinal identifiers reveal neither flag values nor internal canary names.
type ProgressItem struct {
	Number   int        `json:"number"`
	Solved   bool       `json:"solved"`
	Score    int        `json:"score"`
	SolvedAt *time.Time `json:"solved_at,omitempty"`
}
type Progress struct {
	Items  []ProgressItem `json:"items"`
	Solved int            `json:"solved"`
	Score  int            `json:"score"`
}

func (s *Service) Progress(ctx context.Context, p identity.Principal, id string) (Progress, error) {
	if p.SubjectID == "" {
		return Progress{}, identity.ErrUnauthenticated
	}
	return s.store.Progress(ctx, p, id)
}
