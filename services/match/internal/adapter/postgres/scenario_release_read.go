package postgres

import (
	"context"

	policy "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"github.com/jackc/pgx/v5"
)

// One statement gives every projection and guarded write the same completion facts.
// All expected objective names must be awarded in the current progress lineage;
// score visibility and catalog deletion do not change completion.
// notStrandedLease excludes a peer of a generation whose residue an administrator has acknowledged. That peer is
// still registered on a worker that cannot be reached, and stays so until the worker says otherwise, but it is the
// old generation's: it must not make the current generation look as if it were closing.
const notStrandedLease = `NOT EXISTS(SELECT 1 FROM assignment_generations sg WHERE sg.assignment_id=l.assignment_id AND sg.generation=l.generation AND sg.residue_acknowledged_at IS NOT NULL)`

const releaseFacts = `SELECT a.id,COALESCE(cs.release_mode,'auto'),
 (a.retired_at IS NULL AND cs.retired_at IS NULL AND mc.assignment_id=a.id),
 ARRAY(SELECT d.prerequisite_revision_id FROM campaign_scenario_dependencies d
  LEFT JOIN match_current_environments pc ON pc.match_id=e.match_id AND pc.scenario_revision_id=d.prerequisite_revision_id
  LEFT JOIN assignments pa ON pa.id=pc.assignment_id AND pa.retired_at IS NULL
  WHERE d.campaign_id=a.campaign_id AND d.revision_id=a.revision_id AND
   (pa.id IS NULL OR jsonb_array_length(COALESCE(NULLIF(pa.canary_variable,''),'[]')::jsonb)=0 OR EXISTS(
    SELECT 1 FROM jsonb_array_elements(COALESCE(NULLIF(pa.canary_variable,''),'[]')::jsonb) f
    WHERE NOT EXISTS(SELECT 1 FROM score_awards aw WHERE aw.progress_root=pa.progress_root AND aw.objective_key=f->>'name' AND aw.kind='flag')))
  ORDER BY d.prerequisite_revision_id),
 (a.suspend_pending OR EXISTS(SELECT 1 FROM access_leases l WHERE l.assignment_id=a.id AND l.revoked_at IS NOT NULL AND l.deregistered_at IS NULL AND ` + notStrandedLease + `))
 FROM assignments a
 LEFT JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 LEFT JOIN match_environments e ON e.assignment_id=a.id
 LEFT JOIN match_current_environments mc ON mc.match_id=e.match_id AND mc.scenario_revision_id=a.revision_id
 WHERE a.id=ANY($1)`

type releaseQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readReleases(ctx context.Context, q releaseQuerier, ids []string) (map[string]policy.Decision, error) {
	out := map[string]policy.Decision{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.Query(ctx, releaseFacts, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var mode policy.Mode
		var current *bool
		var closing bool
		var missing []string
		if err = rows.Scan(&id, &mode, &current, &missing, &closing); err != nil {
			return nil, err
		}
		d := policy.Evaluate(mode, current != nil && *current, missing)
		d.Closing = closing
		out[id] = d
	}
	return out, rows.Err()
}
func requireRelease(ctx context.Context, q releaseQuerier, id string) error {
	decisions, err := readReleases(ctx, q, []string{id})
	if err != nil {
		return err
	}
	return decisions[id].Check()
}
