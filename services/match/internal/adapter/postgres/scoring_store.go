package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ScoringStore struct{ pool *pgxpool.Pool }

func NewScoringStore(pool *pgxpool.Pool) *ScoringStore { return &ScoringStore{pool: pool} }

func (s *ScoringStore) TeamScores(ctx context.Context, campaignID string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id, COALESCE(SUM(awarded_score),0) FROM included_score_awards WHERE campaign_id=$1 GROUP BY team_id`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, rows.Err()
}

// Submit serializes one environment against lifecycle changes; other teams remain independent.
func (s *ScoringStore) Submit(ctx context.Context, key []byte, p identity.Principal, assignmentID, value string) (scoring.Result, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return scoring.Result{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
		return scoring.Result{}, err
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='2s'`); err != nil {
		return scoring.Result{}, err
	}
	var openAt, closeAt time.Time
	var campaignID, teamID, matchID, redSeatID, state string
	var generation int
	var active, adminPaused bool
	var outcome *string
	var flags []byte
	var flag string
	// Follow lifecycle's campaign → team → assignment lock order. Reading
	// membership only after assignment would deadlock with a team switch.
	if err = lockAssignmentOwnership(ctx, tx, assignmentID); err != nil {
		return scoring.Result{}, securityErr(err)
	}
	err = tx.QueryRow(ctx, `SELECT c.id,c.state,c.window_open_at,c.window_close_at FROM campaigns c JOIN assignments a ON a.campaign_id=c.id WHERE a.id=$1 FOR SHARE OF c`, assignmentID).Scan(&campaignID, &state, &openAt, &closeAt)
	if err != nil {
		return scoring.Result{}, securityErr(err)
	}
	err = tx.QueryRow(ctx, `SELECT red.team_id,m.id,red.id,a.generation,a.canary_variable,a.admin_paused,a.active,a.outcome FROM assignments a
 JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats red ON red.match_id=m.id AND red.role='red'
	 WHERE a.id=$1 AND a.retired_at IS NULL FOR UPDATE OF a`, assignmentID).Scan(&teamID, &matchID, &redSeatID, &generation, &flags, &adminPaused, &active, &outcome)
	if errors.Is(err, pgx.ErrNoRows) {
		return scoring.Result{}, identity.ErrForbidden
	}
	if err != nil {
		return scoring.Result{}, err
	}
	if err = authorization.Check(p, authorization.FlagSubmit, identity.Bounds{CampaignID: campaignID, TeamID: teamID, AssignmentID: assignmentID, Generation: generation}); err != nil {
		return scoring.Result{}, err
	}
	if p.Kind == identity.User {
		var userID string
		err = tx.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 AND member_user_id=$3 FOR SHARE`, campaignID, teamID, p.SubjectID).Scan(&userID)
		if err == pgx.ErrNoRows {
			return scoring.Result{}, identity.ErrForbidden
		}
		if err != nil {
			return scoring.Result{}, err
		}
	}
	if p.TokenID != "" {
		var valid bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM api_credentials WHERE id=$1 AND revoked_at IS NULL AND expires_at>now())`, p.TokenID).Scan(&valid)
		if err != nil {
			return scoring.Result{}, err
		}
		if !valid {
			return scoring.Result{}, identity.ErrUnauthenticated
		}
	}
	if p.SourceCredential != "" {
		var valid bool
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM team_tokens WHERE token_hash=$1 AND revoked_at IS NULL AND expires_at>now())`, p.SourceCredential).Scan(&valid)
		if err != nil {
			return scoring.Result{}, err
		}
		if !valid {
			return scoring.Result{}, identity.ErrUnauthenticated
		}
	}
	sourceLoginID := ""
	if p.SourceCredential != "" {
		sourceLoginID = string(canary.ComputeDigest(key, canary.Value(p.SourceCredential)))[:24]
	}
	var successfulAt *time.Time
	audit := func(result scoring.Result, foreign string) (scoring.Result, error) {
		err := tx.QueryRow(ctx, `INSERT INTO flag_submissions(campaign_id,team_id,subject_id,credential_id,assignment_id,match_id,generation,objective_key,input_digest,result,score_delta,foreign_team_id,auth_method,source_login_id,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,COALESCE($15::timestamptz,now())) RETURNING id`, campaignID, teamID, p.SubjectID, p.TokenID, assignmentID, matchID, generation, flag, string(canary.ComputeDigest(key, canary.Value(value))), result.Status, result.ScoreDelta, foreign, p.AuthMethod, sourceLoginID, successfulAt).Scan(&result.SubmissionID)
		if err != nil {
			return scoring.Result{}, err
		}
		return result, tx.Commit(ctx)
	}
	if p.TokenID != "" && slices.Contains(p.Scopes, authorization.FlagSubmit) && (!active || outcome == nil || campaign.Outcome(*outcome) != campaign.OutcomeReady) {
		audited, auditErr := audit(scoring.Result{Status: "denied"}, "")
		if auditErr != nil {
			return scoring.Result{}, auditErr
		}
		return audited, identity.ErrForbidden
	}
	if adminPaused {
		audited, auditErr := audit(scoring.Result{Status: "denied"}, "")
		if auditErr != nil {
			return scoring.Result{}, auditErr
		}
		return audited, identity.ErrForbidden
	}
	if err = requireRelease(ctx, tx, assignmentID); err != nil {
		audited, auditErr := audit(scoring.Result{Status: "locked"}, "")
		if auditErr != nil {
			return scoring.Result{}, auditErr
		}
		return audited, err
	}
	now := time.Now()
	if state != "open" || now.Before(openAt) || !now.Before(closeAt) {
		audited, auditErr := audit(scoring.Result{Status: "closed"}, "")
		if auditErr != nil {
			return scoring.Result{}, auditErr
		}
		return audited, scoring.ErrClosed
	}
	var specs []struct {
		Name  string `json:"name"`
		Value int    `json:"value"`
	}
	if len(flags) > 0 {
		if err = json.Unmarshal(flags, &specs); err != nil {
			return scoring.Result{}, err
		}
	}
	var points int
	rows, err := tx.Query(ctx, `SELECT objective_key,digest FROM flag_instances WHERE assignment_id=$1 AND generation=$2`, assignmentID, generation)
	if err != nil {
		return scoring.Result{}, err
	}
	digests := map[string]string{}
	for rows.Next() {
		var objective, digest string
		if err = rows.Scan(&objective, &digest); err != nil {
			rows.Close()
			return scoring.Result{}, err
		}
		digests[objective] = digest
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return scoring.Result{}, err
	}
	for _, f := range specs {
		digest, ok := digests[f.Name]
		if !ok {
			return scoring.Result{}, errors.New("missing objective digest")
		}
		if canary.Verify(key, canary.Value(value), canary.Digest(digest)) {
			flag = f.Name
			points = f.Value
			break
		}
	}
	if flag == "" {
		foreign := ""
		err = tx.QueryRow(ctx, `SELECT seat.team_id FROM flag_instances f JOIN assignments a ON a.id=f.assignment_id JOIN assignment_match_scope m ON m.assignment_id=a.id JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' WHERE f.digest=$1 AND a.campaign_id=$2 AND a.generation=f.generation AND a.retired_at IS NULL AND seat.team_id<>$3 ORDER BY seat.team_id LIMIT 1`, string(canary.ComputeDigest(key, canary.Value(value))), campaignID, teamID).Scan(&foreign)
		if err != nil && err != pgx.ErrNoRows {
			return scoring.Result{}, err
		}
		return audit(scoring.Result{Status: "incorrect"}, foreign)
	}
	// Check the immutable lineage award before acquiring the shared objective lock.
	var previous int
	err = tx.QueryRow(ctx, `SELECT awarded_score FROM score_awards WHERE progress_root=(SELECT progress_root FROM assignments WHERE id=$1) AND objective_key=$2`, assignmentID, flag).Scan(&previous)
	if err == nil {
		return audit(scoring.Result{Status: "already_solved", AwardedScore: previous}, "")
	}
	if err != pgx.ErrNoRows {
		return scoring.Result{}, err
	}
	basePoints := points
	points, solveOrder, awardTime, err := lockedFlagAward(ctx, tx, campaignID, assignmentID, teamID, flag, basePoints)
	if err != nil {
		return scoring.Result{}, err
	}
	var eventID int64
	keyName := assignmentID + ":" + flag
	err = tx.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata) VALUES($1,$2,$3,'flag',$4,$8,jsonb_build_object('generation',$5::int,'match_id',$6::text,'red_seat_id',$7::text,'solve_order',$9::int,'scoring_policy',(SELECT scoring_policy FROM campaigns WHERE id=$1))) RETURNING id`, campaignID, assignmentID, keyName, basePoints, generation, matchID, redSeatID, awardTime, solveOrder).Scan(&eventID)
	if err != nil {
		return scoring.Result{}, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,match_id,red_seat_id) VALUES($1,$2,$3,$4,$5,'flag',$6,$9,$7,$8) ON CONFLICT DO NOTHING`, eventID, campaignID, assignmentID, teamID, keyName, points, matchID, redSeatID, awardTime)
	if err != nil {
		return scoring.Result{}, err
	}
	if tag.RowsAffected() == 0 {
		return scoring.Result{}, errors.New("award conflict after objective accounting")
	}
	successfulAt = &awardTime
	return audit(scoring.Result{Status: "correct", ScoreDelta: points, AwardedScore: points}, "")
}

type Standing struct {
	CampaignID string
	TeamID     string
	TeamName   string
	Score      int
	ReachedAt  *time.Time
}
type HistoryPoint struct {
	TeamID    string
	AwardedAt time.Time
	Score     int
}

func (s *ScoringStore) Standings(ctx context.Context, campaignID string) ([]Standing, error) {
	rows, err := s.pool.Query(ctx, `WITH totals AS (
 SELECT t.campaign_id,t.team_id,t.name,COALESCE(SUM(a.awarded_score),0)::int AS score
 FROM campaign_teams t
 LEFT JOIN included_score_awards a ON a.campaign_id=t.campaign_id AND a.team_id=t.team_id
 WHERE ($1='' OR t.campaign_id=$1)
 AND EXISTS (SELECT 1 FROM match_seats seat WHERE seat.campaign_id=t.campaign_id AND seat.team_id=t.team_id AND seat.role='red')
 GROUP BY t.campaign_id,t.team_id,t.name
), history AS (
 SELECT campaign_id,team_id,awarded_at,event_id,awarded_score,
        SUM(awarded_score) OVER (PARTITION BY campaign_id,team_id ORDER BY awarded_at,event_id) AS cumulative
 FROM included_score_awards WHERE ($1='' OR campaign_id=$1)
)
SELECT t.campaign_id,t.team_id,t.name,t.score,
       (SELECT h.awarded_at FROM history h WHERE h.campaign_id=t.campaign_id AND h.team_id=t.team_id
        AND t.score<>0 AND h.cumulative=t.score ORDER BY h.awarded_at,h.event_id LIMIT 1) AS reached_at
FROM totals t ORDER BY t.score DESC,reached_at ASC NULLS LAST,t.team_id`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Standing
	for rows.Next() {
		var x Standing
		if err := rows.Scan(&x.CampaignID, &x.TeamID, &x.TeamName, &x.Score, &x.ReachedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s *ScoringStore) History(ctx context.Context, campaignID string) ([]HistoryPoint, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id,awarded_at,awarded_score FROM included_score_awards WHERE campaign_id=$1 ORDER BY awarded_at,event_id`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryPoint
	for rows.Next() {
		var x HistoryPoint
		if err := rows.Scan(&x.TeamID, &x.AwardedAt, &x.Score); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *ScoringStore) AllTeamHistory(ctx context.Context, campaignID, teamID string) ([]HistoryPoint, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id,awarded_at,awarded_score FROM included_score_awards WHERE campaign_id=$1 AND team_id=$2 ORDER BY awarded_at,event_id`, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryPoint
	for rows.Next() {
		var x HistoryPoint
		if err := rows.Scan(&x.TeamID, &x.AwardedAt, &x.Score); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *ScoringStore) TeamHistory(ctx context.Context, campaignID, teamID string) ([]HistoryPoint, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id,awarded_at,awarded_score FROM included_score_awards WHERE campaign_id=$1 AND team_id=$2 ORDER BY awarded_at,event_id`, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HistoryPoint
	for rows.Next() {
		var x HistoryPoint
		if err := rows.Scan(&x.TeamID, &x.AwardedAt, &x.Score); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func (s *ScoringStore) AllStandings(ctx context.Context) ([]Standing, error) {
	return s.Standings(ctx, "")
}
