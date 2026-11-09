package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"time"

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

// Submit verifies a value and records its first award in one serializable transaction.
func (s *ScoringStore) Submit(ctx context.Context, key []byte, p identity.Principal, assignmentID, value string) (scoring.Result, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return scoring.Result{}, err
	}
	defer tx.Rollback(ctx)
	var openAt, closeAt time.Time
	var campaignID, teamID, matchID, redSeatID, state string
	var generation int
	var flags []byte
	// Follow lifecycle's campaign → team → assignment lock order. Reading
	// membership only after assignment would deadlock with a team switch.
	if err = lockAssignmentOwnership(ctx, tx, assignmentID); err != nil {
		return scoring.Result{}, securityErr(err)
	}
	err = tx.QueryRow(ctx, `SELECT c.id,c.state,c.window_open_at,c.window_close_at FROM campaigns c JOIN assignments a ON a.campaign_id=c.id WHERE a.id=$1 FOR SHARE OF c`, assignmentID).Scan(&campaignID, &state, &openAt, &closeAt)
	if err != nil {
		return scoring.Result{}, securityErr(err)
	}
	err = tx.QueryRow(ctx, `SELECT red.team_id,m.id,red.id,a.generation,a.canary_variable FROM assignments a
 JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats red ON red.match_id=m.id AND red.role='red'
 WHERE a.id=$1 AND a.retired_at IS NULL AND NOT a.admin_paused FOR UPDATE OF a`, assignmentID).Scan(&teamID, &matchID, &redSeatID, &generation, &flags)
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
	if err = requireRelease(ctx, tx, assignmentID); err != nil {
		return scoring.Result{}, err
	}
	now := time.Now()
	if state != "open" || now.Before(openAt) || !now.Before(closeAt) {
		return scoring.Result{}, scoring.ErrClosed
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
	var flag string
	var points int
	for _, f := range specs {
		digest, err := lookupDigest(ctx, tx, assignmentID, generation, f.Name)
		if err != nil {
			return scoring.Result{}, err
		}
		if canary.Verify(key, canary.Value(value), canary.Digest(digest)) {
			flag = f.Name
			points = f.Value
			break
		}
	}
	if flag == "" {
		if err = tx.Commit(ctx); err != nil {
			return scoring.Result{}, err
		}
		return scoring.Result{Status: "incorrect"}, nil
	}
	// Current rule is fixed until a scenario declares a decay policy.
	var eventID int64
	keyName := assignmentID + ":" + flag
	err = tx.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata) VALUES($1,$2,$3,'flag',$4,now(),jsonb_build_object('generation',$5::int,'match_id',$6::text,'red_seat_id',$7::text)) RETURNING id`, campaignID, assignmentID, keyName, points, generation, matchID, redSeatID).Scan(&eventID)
	if err != nil {
		return scoring.Result{}, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,match_id,red_seat_id) VALUES($1,$2,$3,$4,$5,'flag',$6,now(),$7,$8) ON CONFLICT DO NOTHING`, eventID, campaignID, assignmentID, teamID, keyName, points, matchID, redSeatID)
	if err != nil {
		return scoring.Result{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return scoring.Result{}, err
	}
	if tag.RowsAffected() == 0 {
		return scoring.Result{Status: "already_solved", AwardedScore: points}, nil
	}
	return scoring.Result{Status: "correct", ScoreDelta: points, AwardedScore: points}, nil
}
func lookupDigest(ctx context.Context, tx pgx.Tx, assignment string, generation int, key string) (string, error) {
	var d string
	err := tx.QueryRow(ctx, `SELECT digest FROM flag_instances WHERE assignment_id=$1 AND generation=$2 AND objective_key=$3`, assignment, generation, key).Scan(&d)
	return d, err
}

type Standing struct {
	TeamID string
	Score  int
}
type HistoryPoint struct {
	TeamID    string
	AwardedAt time.Time
	Score     int
}

func (s *ScoringStore) Standings(ctx context.Context, campaignID string) ([]Standing, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id,SUM(awarded_score) FROM included_score_awards WHERE campaign_id=$1 GROUP BY team_id ORDER BY SUM(awarded_score) DESC,team_id`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Standing
	for rows.Next() {
		var x Standing
		if err := rows.Scan(&x.TeamID, &x.Score); err != nil {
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

func (s *ScoringStore) AllTeamHistory(ctx context.Context, teamID string) ([]HistoryPoint, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id,awarded_at,awarded_score FROM included_score_awards WHERE campaign_id||':'||team_id=$1 ORDER BY awarded_at,event_id`, teamID)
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
	rows, err := s.pool.Query(ctx, `SELECT campaign_id||':'||team_id,SUM(awarded_score) FROM included_score_awards GROUP BY campaign_id,team_id ORDER BY SUM(awarded_score) DESC,team_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Standing
	for rows.Next() {
		var x Standing
		if err := rows.Scan(&x.TeamID, &x.Score); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
