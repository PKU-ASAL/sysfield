package postgres

import (
	"context"
	"fmt"
	"strings"
)

func (s *Store) PrometheusMetrics(ctx context.Context) (string, error) {
	var b strings.Builder
	var riverReady bool
	if err := s.pool.QueryRow(ctx, `SELECT to_regclass('river_job') IS NOT NULL`).Scan(&riverReady); err != nil {
		return "", err
	}
	queries := []struct{ name, help, query, label string }{
		{"cyberfield_competitions", "Competition count by lifecycle state.", `SELECT state,count(*) FROM competitions GROUP BY state`, "state"},
		{"cyberfield_preparations", "Competition preparation count by lifecycle state.", `SELECT state,count(*) FROM preparations GROUP BY state`, "state"},
		{"cyberfield_preparation_items", "Competition preparation item count by stage.", `SELECT stage,count(*) FROM preparation_items GROUP BY stage`, "stage"},
		{"cyberfield_preparation_aborts", "Preparation abort operation count by lifecycle state.", `SELECT state,count(*) FROM preparation_abort_operations GROUP BY state`, "state"},
		{"cyberfield_preparation_abort_targets", "Preparation abort cleanup target count by lifecycle state.", `SELECT state,count(*) FROM preparation_cleanup_targets WHERE abort_operation_id IS NOT NULL GROUP BY state`, "state"},
		{"cyberfield_preparation_abort_blocks", "Blocked preparation abort cleanup target count by stable classification.", `SELECT blocked_class,count(*) FROM preparation_cleanup_targets WHERE abort_operation_id IS NOT NULL AND state='blocked' GROUP BY blocked_class`, "class"},
		{"cyberfield_assignments", "Competition assignment count.", `SELECT 'all',count(*) FROM assignments WHERE competition_id IS NOT NULL`, "scope"},
		{"cyberfield_observation_sources", "External observation source count by type and health.", `SELECT source_type||':'||status,count(*) FROM observation_sources GROUP BY source_type,status`, "status"},
		{"cyberfield_sandboxes", "Sandbox count by lifecycle state.", `SELECT state,count(*) FROM sandboxes GROUP BY state`, "state"},
		{"cyberfield_connections", "Connection count by lifecycle state.", `SELECT state,count(*) FROM connections GROUP BY state`, "state"},
		{"cyberfield_access_leases", "Access Lease count by lifecycle state.", `SELECT state,count(*) FROM access_leases GROUP BY state`, "state"},
		{"cyberfield_initializations", "Sandbox initialization count by state.", `SELECT state,count(*) FROM initializations GROUP BY state`, "state"},
		{"cyberfield_job_intents", "Durable job intent count by type and dispatch state.", `SELECT job_type||':'||CASE WHEN dispatched_at IS NULL THEN 'pending' ELSE 'dispatched' END,count(*) FROM job_intents GROUP BY 1`, "status"},
	}
	if riverReady {
		queries = append(queries, struct{ name, help, query, label string }{"cyberfield_river_jobs", "River job count by state.", `SELECT state,count(*) FROM river_job GROUP BY state`, "state"})
	} else {
		b.WriteString("# HELP cyberfield_river_jobs River job count by state.\n# TYPE cyberfield_river_jobs gauge\n")
	}
	for _, q := range queries {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n", q.name, q.help, q.name)
		rows, err := s.pool.Query(ctx, q.query)
		if err != nil {
			return "", err
		}
		for rows.Next() {
			var label string
			var count int64
			if err := rows.Scan(&label, &count); err != nil {
				rows.Close()
				return "", err
			}
			parts := strings.SplitN(label, ":", 2)
			if len(parts) == 2 {
				fmt.Fprintf(&b, "%s{type=%q,%s=%q} %d\n", q.name, parts[0], q.label, parts[1], count)
			} else {
				fmt.Fprintf(&b, "%s{%s=%q} %d\n", q.name, q.label, label, count)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return "", err
		}
		rows.Close()
	}
	rows, err := s.pool.Query(ctx, `SELECT state,COALESCE(AVG(EXTRACT(EPOCH FROM updated_at-created_at)),0) FROM initializations GROUP BY state`)
	if err != nil {
		return "", err
	}
	b.WriteString("# HELP cyberfield_initialization_duration_seconds Average initialization lifecycle duration by state.\n# TYPE cyberfield_initialization_duration_seconds gauge\n")
	for rows.Next() {
		var state string
		var duration float64
		if err := rows.Scan(&state, &duration); err != nil {
			rows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "cyberfield_initialization_duration_seconds{state=%q} %.3f\n", state, duration)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT stage,COALESCE(AVG(EXTRACT(EPOCH FROM updated_at-created_at)),0) FROM preparation_items GROUP BY stage`)
	if err != nil {
		return "", err
	}
	b.WriteString("# HELP cyberfield_preparation_item_duration_seconds Average preparation item age by stage.\n# TYPE cyberfield_preparation_item_duration_seconds gauge\n")
	for rows.Next() {
		var stage string
		var duration float64
		if err := rows.Scan(&stage, &duration); err != nil {
			rows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "cyberfield_preparation_item_duration_seconds{stage=%q} %.3f\n", stage, duration)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	rows, err = s.pool.Query(ctx, `SELECT last_error_class,count(*) FROM initializations WHERE last_error_class<>'' GROUP BY last_error_class`)
	if err != nil {
		return "", err
	}
	b.WriteString("# HELP cyberfield_initialization_failures Initialization failures by stable classification.\n# TYPE cyberfield_initialization_failures gauge\n")
	for rows.Next() {
		var class string
		var count int64
		if err := rows.Scan(&class, &count); err != nil {
			rows.Close()
			return "", err
		}
		fmt.Fprintf(&b, "cyberfield_initialization_failures{class=%q} %d\n", class, count)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	var seconds float64
	if riverReady {
		if err := s.pool.QueryRow(ctx, `SELECT COALESCE(GREATEST(EXTRACT(EPOCH FROM now()-MIN(scheduled_at)),0),0) FROM river_job WHERE state='scheduled'`).Scan(&seconds); err != nil {
			return "", err
		}
	}
	fmt.Fprintf(&b, "# HELP cyberfield_river_oldest_snooze_age_seconds Age of the oldest scheduled River snooze.\n# TYPE cyberfield_river_oldest_snooze_age_seconds gauge\ncyberfield_river_oldest_snooze_age_seconds %.0f\n", seconds)
	return b.String(), nil
}
