package archivedexport

import (
	"errors"
	"io"

	"github.com/jackc/pgx/v5"
)

func writeTableRows(w io.Writer, rows pgx.Rows, name string) error {
	count := 0
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		if _, err := w.Write(append(raw, '\n')); err != nil {
			return err
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if name == "flag_submission_history_metadata" && count != 1 {
		return errors.New("audit history metadata is missing or ambiguous")
	}
	return nil
}

// Each query is fixed at build time so an export cannot select secrets or use
// a caller-supplied table or path. JSONL keeps large event tables streamable.
var exportTables = []struct{ name, query string }{
	{"scenario_dependencies", `SELECT to_jsonb(d) FROM campaign_scenario_dependencies d WHERE campaign_id=$1 ORDER BY revision_id,prerequisite_revision_id`},
	{"scenario_operations", `SELECT to_jsonb(o) FROM campaign_scenario_operations o WHERE campaign_id=$1 ORDER BY created_at,idempotency_key`},
	{"current_environments", `SELECT to_jsonb(e) FROM match_current_environments e JOIN matches m ON m.id=e.match_id WHERE m.campaign_id=$1 ORDER BY e.match_id,e.scenario_revision_id`},
	{"campaign", `SELECT to_jsonb(c)-'access_code_hash' FROM campaigns c WHERE c.id=$1`},
	{"campaign_scenarios", `SELECT to_jsonb(s) FROM campaign_scenarios s WHERE s.campaign_id=$1 ORDER BY s.ordinal`},
	{"scenarios", `SELECT to_jsonb(s) FROM scenarios s JOIN campaign_scenarios cs ON cs.revision_id=s.revision_id WHERE cs.campaign_id=$1 ORDER BY cs.ordinal`},
	{"team_identity_events", `SELECT to_jsonb(e) FROM team_identity_events e WHERE campaign_id=$1 ORDER BY occurred_at,id`},
	{"teams", `SELECT to_jsonb(t)-'invited_student_id'-'invited_issuer' FROM campaign_teams t WHERE t.campaign_id=$1 ORDER BY t.team_id`},
	{"announcements", `SELECT to_jsonb(a) FROM campaign_announcements a WHERE a.campaign_id=$1 ORDER BY a.id`},
	{"matches", `SELECT to_jsonb(m) FROM matches m WHERE m.campaign_id=$1 ORDER BY m.id`},
	{"match_seats", `SELECT to_jsonb(s) FROM match_seats s WHERE s.campaign_id=$1 ORDER BY s.match_id,s.role`},
	{"match_observers", `SELECT to_jsonb(o) FROM match_observers o JOIN matches m ON m.id=o.match_id WHERE m.campaign_id=$1 ORDER BY o.match_id`},
	{"match_environments", `SELECT to_jsonb(e) FROM match_environments e WHERE e.campaign_id=$1 ORDER BY e.match_id,e.ordinal`},
	{"assignments", `SELECT to_jsonb(a) FROM assignments a WHERE a.campaign_id=$1 ORDER BY a.id`},
	{"assignment_generations", `SELECT to_jsonb(g) FROM assignment_generations g JOIN assignments a ON a.id=g.assignment_id WHERE a.campaign_id=$1 ORDER BY g.assignment_id,g.generation`},
	{"assignment_cleanup", `SELECT to_jsonb(c) FROM assignment_cleanup c JOIN assignments a ON a.id=c.assignment_id WHERE a.campaign_id=$1 ORDER BY c.assignment_id`},
	{"flag_instances", `SELECT to_jsonb(f) FROM flag_instances f JOIN assignments a ON a.id=f.assignment_id WHERE a.campaign_id=$1 ORDER BY f.assignment_id,f.generation,f.objective_key`},
	{"assignment_events", `SELECT to_jsonb(e) FROM assignment_events e JOIN assignments a ON a.id=e.assignment_id WHERE a.campaign_id=$1 ORDER BY e.id`},
	{"reset_requests", `SELECT to_jsonb(r) FROM reset_requests r JOIN assignments a ON a.id=r.assignment_id WHERE a.campaign_id=$1 ORDER BY r.created_at,r.id`},
	{"flag_submissions", `SELECT to_jsonb(s)-'input_digest' FROM flag_submissions s WHERE campaign_id=$1 ORDER BY occurred_at,id`},
	{"flag_submission_history_metadata", `SELECT jsonb_build_object('campaign_id',$1::text,'complete_since',applied_at) FROM public.schema_migrations WHERE name='030_submission_audit.sql'`},
	{"scoring_events", `SELECT to_jsonb(e) FROM scoring_events e WHERE e.campaign_id=$1 ORDER BY e.id`},
	{"score_awards", `SELECT to_jsonb(a) FROM score_awards a WHERE a.campaign_id=$1 ORDER BY a.awarded_at,a.event_id`},
	{"observation_references", `SELECT to_jsonb(o) FROM observations o JOIN assignments a ON a.id=o.assignment_id WHERE a.campaign_id=$1 ORDER BY o.assignment_id,o.occurred_at`},
}
