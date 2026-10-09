package postgres

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/generationquery"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"time"
)

func (s *AssignmentRepository) List(ctx context.Context, id string) ([]generationquery.Generation, error) {
	var cid, team, rev string
	var current int
	if err := s.pool.QueryRow(ctx, `SELECT campaign_id,team_id,revision_id,generation FROM assignments WHERE id=$1`, id).Scan(&cid, &team, &rev, &current); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT generation,MIN(created_at),MAX(CASE WHEN released_at IS NOT NULL THEN released_at END),BOOL_AND(released_at IS NOT NULL) FROM assignment_subnets WHERE assignment_id=$1 GROUP BY generation ORDER BY generation`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []generationquery.Generation{}
	for rows.Next() {
		var g int
		var started time.Time
		var ended *time.Time
		var released bool
		if err := rows.Scan(&g, &started, &ended, &released); err != nil {
			return nil, err
		}
		top, _ := campaign.DeriveTopologyName(cid, team, rev, g)
		out = append(out, generationquery.Generation{AssignmentID: id, Generation: g, StartedAt: started, EndedAt: ended, Topology: top, Released: released})
	}
	if len(out) == 0 {
		top, _ := campaign.DeriveTopologyName(cid, team, rev, current)
		out = append(out, generationquery.Generation{AssignmentID: id, Generation: current, Topology: top})
	}
	return out, rows.Err()
}

var _ = fmt.Sprintf
