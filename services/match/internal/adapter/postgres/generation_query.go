package postgres

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/generationquery"
)

func (s *AssignmentRepository) List(ctx context.Context, id string) ([]generationquery.Generation, error) {
	rows, err := s.pool.Query(ctx, `SELECT g.generation,g.started_at,g.ended_at,g.topology,COALESCE(s.released_at IS NOT NULL,false) FROM assignment_generations g LEFT JOIN assignment_subnets s ON s.assignment_id=g.assignment_id AND s.generation=g.generation WHERE g.assignment_id=$1 ORDER BY g.generation`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []generationquery.Generation{}
	for rows.Next() {
		g := generationquery.Generation{AssignmentID: id}
		if err := rows.Scan(&g.Generation, &g.StartedAt, &g.EndedAt, &g.Topology, &g.Released); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}
