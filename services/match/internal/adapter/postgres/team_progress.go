package postgres

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/teamprogress"
	"github.com/jackc/pgx/v5"
	"time"
)

// Progress uses one snapshot and a fixed number of batched queries per page.
func (s *ScoringStore) ProgressTeams(ctx context.Context, campaign, after, search string, limit int) (teamprogress.Page, error) {
	out := teamprogress.Page{Teams: []teamprogress.Team{}, SnapshotAt: time.Now().UTC()}
	if limit < 1 || limit > 50 {
		limit = 25
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT t.team_id,t.name,t.contact_email,COALESCE(t.member_user_id::text,''),u.activated_at IS NOT NULL FROM campaign_teams t LEFT JOIN users u ON u.id=t.member_user_id WHERE t.campaign_id=$1 AND t.team_id>$2 AND ($3='' OR strpos(lower(t.name),lower($3))>0 OR strpos(t.team_id,$3)>0) ORDER BY t.team_id LIMIT $4`, campaign, after, search, limit+1)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var t teamprogress.Team
		t.Matches = []teamprogress.Match{}
		if err = rows.Scan(&t.ID, &t.Name, &t.Email, &t.UserID, &t.Activated); err != nil {
			rows.Close()
			return out, err
		}
		out.Teams = append(out.Teams, t)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Teams) > limit {
		out.Teams = out.Teams[:limit]
		out.Next = out.Teams[limit-1].ID
	}
	if len(out.Teams) == 0 {
		return out, tx.Commit(ctx)
	}
	ids := []string{}
	teamIndex := map[string]int{}
	for i, t := range out.Teams {
		ids = append(ids, t.ID)
		teamIndex[t.ID] = i
	}
	rows, err = tx.Query(ctx, `WITH members AS(SELECT match_id,team_id,role FROM match_seats WHERE campaign_id=$1 UNION SELECT o.match_id,o.team_id,'observer' FROM match_observers o JOIN matches m ON m.id=o.match_id WHERE m.campaign_id=$1) SELECT s.team_id,m.id,s.role,m.red_team_id,red.name,COALESCE(m.blue_team_id,''),COALESCE(blue.name,'') FROM members s JOIN matches m ON m.id=s.match_id JOIN campaign_teams red ON red.campaign_id=m.campaign_id AND red.team_id=m.red_team_id LEFT JOIN campaign_teams blue ON blue.campaign_id=m.campaign_id AND blue.team_id=m.blue_team_id WHERE s.team_id=ANY($2) ORDER BY s.team_id,m.id`, campaign, ids)
	if err != nil {
		return out, err
	}
	matchIDs := []string{}
	locations := map[string][][2]int{}
	for rows.Next() {
		var teamID string
		var m teamprogress.Match
		m.Lanes = []teamprogress.Lane{}
		if err = rows.Scan(&teamID, &m.ID, &m.Role, &m.RedTeamID, &m.RedName, &m.BlueTeamID, &m.BlueName); err != nil {
			rows.Close()
			return out, err
		}
		i := teamIndex[teamID]
		j := len(out.Teams[i].Matches)
		out.Teams[i].Matches = append(out.Teams[i].Matches, m)
		if _, ok := locations[m.ID]; !ok {
			matchIDs = append(matchIDs, m.ID)
		}
		locations[m.ID] = append(locations[m.ID], [2]int{i, j})
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows, err = tx.Query(ctx, `SELECT mc.match_id,a.id,a.revision_id,cs.display_name,cs.ordinal,a.generation,
 CASE WHEN a.suspend_pending THEN 'suspending' WHEN a.admin_paused THEN 'admin_paused' WHEN a.outcome='failed' THEN 'failed' WHEN NOT a.active THEN 'inactive' WHEN a.outcome='ready' THEN 'ready' ELSE 'preparing' END,
 COALESCE((SELECT jsonb_agg(jsonb_build_object('number',f.n,'key',f.item->>'name','points',COALESCE((f.item->>'value')::int,0),'solved',aw.event_id IS NOT NULL,'solved_at',aw.awarded_at,'award_generation',(ev.metadata->>'generation')::int) ORDER BY f.n) FROM jsonb_array_elements(COALESCE(NULLIF(a.canary_variable,''),'[]')::jsonb) WITH ORDINALITY f(item,n) LEFT JOIN score_awards aw ON aw.progress_root=a.progress_root AND aw.objective_key=f.item->>'name' AND aw.kind='flag' LEFT JOIN scoring_events ev ON ev.id=aw.event_id),'[]'::jsonb),
 (SELECT count(*) FROM flag_submissions fs WHERE fs.assignment_id=a.id AND fs.foreign_team_id<>'')
 FROM match_current_environments mc JOIN assignments a ON a.id=mc.assignment_id JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id WHERE mc.match_id=ANY($1) AND a.retired_at IS NULL AND cs.retired_at IS NULL ORDER BY mc.match_id,cs.ordinal,a.id`, matchIDs)
	if err != nil {
		return out, err
	}
	type entry struct {
		match string
		lane  teamprogress.Lane
	}
	entries := []entry{}
	assignmentIDs := []string{}
	for rows.Next() {
		var e entry
		var raw []byte
		if err = rows.Scan(&e.match, &e.lane.AssignmentID, &e.lane.RevisionID, &e.lane.Name, &e.lane.Ordinal, &e.lane.Generation, &e.lane.State, &raw, &e.lane.ForeignSubmissions); err != nil {
			rows.Close()
			return out, err
		}
		if err = json.Unmarshal(raw, &e.lane.Goals); err != nil {
			rows.Close()
			return out, err
		}
		e.lane.Total = len(e.lane.Goals)
		for _, g := range e.lane.Goals {
			if g.Solved {
				e.lane.Solved++
			}
		}
		assignmentIDs = append(assignmentIDs, e.lane.AssignmentID)
		entries = append(entries, e)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	decisions, err := readReleases(ctx, tx, assignmentIDs)
	if err != nil {
		return out, err
	}
	for _, e := range entries {
		e.lane.Release = decisions[e.lane.AssignmentID]
		for _, location := range locations[e.match] {
			out.Teams[location[0]].Matches[location[1]].Lanes = append(out.Teams[location[0]].Matches[location[1]].Lanes, e.lane)
		}
	}
	return out, tx.Commit(ctx)
}
