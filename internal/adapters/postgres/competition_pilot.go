package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/pku-asal/cyberfield/internal/sandbox"
)

func (s *Store) CreateCompetition(ctx context.Context, c competition.Competition) error {
	if err := c.Validate(); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO competitions(id,name,state,version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)`, c.ID, c.Name, c.State, c.Version, c.CreatedAt, c.UpdatedAt)
	return mapError(err)
}

func (s *Store) GetCompetition(ctx context.Context, id string) (competition.Competition, error) {
	var c competition.Competition
	var frozen, opened, ended, retain *time.Time
	err := s.pool.QueryRow(ctx, `SELECT id,name,state,version,created_at,updated_at,frozen_at,opened_at,ended_at,retain_until FROM competitions WHERE id=$1`, id).Scan(&c.ID, &c.Name, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &frozen, &opened, &ended, &retain)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, sandbox.ErrNotFound
	}
	c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil = frozen, opened, ended, retain
	return c, mapError(err)
}

func (s *Store) GetCompetitionCommand(ctx context.Context, subjectType, subjectID, key string) (json.RawMessage, bool, error) {
	var result []byte
	err := s.pool.QueryRow(ctx, `SELECT result FROM competition_commands WHERE subject_type=$1 AND subject_id=$2 AND idempotency_key=$3`, subjectType, subjectID, key).Scan(&result)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, mapError(err)
	}
	return append(json.RawMessage(nil), result...), true, nil
}

func (s *Store) SaveCompetitionCommand(ctx context.Context, subjectType, subjectID, key string, result json.RawMessage) error {
	if subjectType == "" || subjectID == "" || key == "" || !json.Valid(result) {
		return competition.ErrInvalidCompetitionResource
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO competition_commands(subject_type,subject_id,idempotency_key,result) VALUES($1,$2,$3,$4) ON CONFLICT (subject_type,subject_id,idempotency_key) DO NOTHING`, subjectType, subjectID, key, result)
	return mapError(err)
}

func (s *Store) UpdateCompetition(ctx context.Context, c competition.Competition, expected int64) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.Version != expected+1 {
		return sandbox.ErrConflict
	}
	tag, err := s.pool.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3,frozen_at=$4,opened_at=$5,ended_at=$6,retain_until=$7 WHERE id=$8 AND version=$9 AND name=$10`, c.State, c.Version, c.UpdatedAt, c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil, c.ID, expected, c.Name)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) AddTeamToCompetition(ctx context.Context, competitionID, teamID string) error {
	return s.addCompetitionMember(ctx, competitionID, teamID, "competition_teams", "team_id")
}

func (s *Store) AddChallengeToCompetition(ctx context.Context, competitionID, challengeID string) error {
	return s.addCompetitionChallenge(ctx, competitionID, challengeID)
}

func (s *Store) addCompetitionChallenge(ctx context.Context, competitionID, challengeID string) error {
	if competitionID == "" || challengeID == "" {
		return competition.ErrInvalidCompetitionResource
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state competition.CompetitionState
	if err := tx.QueryRow(ctx, `SELECT state FROM competitions WHERE id=$1 FOR UPDATE`, competitionID).Scan(&state); err != nil {
		return mapError(err)
	}
	if state != competition.CompetitionDraft {
		return sandbox.ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO competition_challenges(competition_id,challenge_id,revision_id)
		VALUES($1,$2,(SELECT revision_id FROM challenges WHERE id=$2))`, competitionID, challengeID)
	if err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) addCompetitionMember(ctx context.Context, competitionID, memberID, table, column string) error {
	if competitionID == "" || memberID == "" {
		return competition.ErrInvalidCompetitionResource
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state competition.CompetitionState
	if err := tx.QueryRow(ctx, `SELECT state FROM competitions WHERE id=$1 FOR UPDATE`, competitionID).Scan(&state); err != nil {
		return mapError(err)
	}
	if state != competition.CompetitionDraft {
		return sandbox.ErrConflict
	}
	query := `INSERT INTO ` + table + `(competition_id,` + column + `) VALUES($1,$2)`
	if _, err := tx.Exec(ctx, query, competitionID, memberID); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

func (s *Store) ListCompetitionTeams(ctx context.Context, competitionID string) ([]competition.Team, error) {
	rows, err := s.pool.Query(ctx, `SELECT t.id,t.name,t.token_hash FROM teams t JOIN competition_teams ct ON ct.team_id=t.id WHERE ct.competition_id=$1 ORDER BY t.id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []competition.Team
	for rows.Next() {
		var t competition.Team
		if err := rows.Scan(&t.ID, &t.Name, &t.TokenHash); err != nil {
			return nil, mapError(err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ListCompetitionChallenges(ctx context.Context, competitionID string) ([]competition.Challenge, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id,c.name,cc.revision_id FROM challenges c JOIN competition_challenges cc ON cc.challenge_id=c.id WHERE cc.competition_id=$1 ORDER BY c.id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []competition.Challenge
	for rows.Next() {
		var c competition.Challenge
		if err := rows.Scan(&c.ID, &c.Name, &c.RevisionID); err != nil {
			return nil, mapError(err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) SavePreflight(ctx context.Context, competitionID string, report competition.PreflightReport) error {
	checks, err := json.Marshal(report.Checks)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO preflight_reports(id,competition_id,frozen_version,passed,checks,created_at)
		SELECT $1,$2,$3,$4,$5,$6 FROM competitions WHERE id=$2 AND state=$7 AND version=$3`, report.ID, competitionID, report.FrozenVersion, report.Passed(), checks, report.CreatedAt, competition.CompetitionFrozen)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) GetPreflight(ctx context.Context, competitionID, reportID string, frozenVersion int64) (competition.PreflightReport, error) {
	var report competition.PreflightReport
	var checks []byte
	err := s.pool.QueryRow(ctx, `SELECT id,frozen_version,checks,created_at FROM preflight_reports WHERE id=$1 AND competition_id=$2 AND frozen_version=$3`, reportID, competitionID, frozenVersion).Scan(&report.ID, &report.FrozenVersion, &checks, &report.CreatedAt)
	if err != nil {
		return report, mapError(err)
	}
	if err := json.Unmarshal(checks, &report.Checks); err != nil {
		return report, err
	}
	return report, nil
}

func (s *Store) CreatePreparation(ctx context.Context, p competition.Preparation, teams []competition.Team, challenges []competition.Challenge) error {
	if len(teams)*len(challenges) != p.ExpectedItems {
		return competition.ErrInvalidPreparation
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var competitionState competition.CompetitionState
	var competitionVersion int64
	if err := tx.QueryRow(ctx, `SELECT state,version FROM competitions WHERE id=$1 FOR UPDATE`, p.CompetitionID).Scan(&competitionState, &competitionVersion); err != nil {
		return mapError(err)
	}
	if competitionState != competition.CompetitionFrozen || competitionVersion != p.FrozenVersion {
		return sandbox.ErrConflict
	}
	var preflightVersion int64
	if err := tx.QueryRow(ctx, `SELECT frozen_version FROM preflight_reports WHERE id=$1 AND competition_id=$2`, p.PreflightID, p.CompetitionID).Scan(&preflightVersion); err != nil {
		return mapError(err)
	}
	if preflightVersion != p.FrozenVersion {
		return sandbox.ErrConflict
	}
	if err := s.createPreparationTx(ctx, tx, p, teams, challenges, false); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) BeginCompetitionPreparation(ctx context.Context, c competition.Competition, p competition.Preparation, teams []competition.Team, challenges []competition.Challenge, expected int64) error {
	if c.ID != p.CompetitionID || c.Version != expected+1 || c.State != competition.CompetitionPreparing || p.FrozenVersion != expected {
		return competition.ErrInvalidPreparation
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5 AND state=$6 AND name=$7`, c.State, c.Version, c.UpdatedAt, c.ID, expected, competition.CompetitionFrozen, c.Name)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	if err := s.createPreparationTx(ctx, tx, p, teams, challenges, true); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) createPreparationTx(ctx context.Context, tx pgx.Tx, p competition.Preparation, teams []competition.Team, challenges []competition.Challenge, allocateAttempts bool) error {
	if len(teams) != 2 || len(challenges) != 2 || p.ExpectedItems != 4 {
		return competition.ErrInvalidPreparation
	}
	if _, err := tx.Exec(ctx, `INSERT INTO preparations(id,competition_id,frozen_version,preflight_id,state,expected_items,version,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, p.ID, p.CompetitionID, p.FrozenVersion, p.PreflightID, p.State, p.ExpectedItems, p.Version, p.CreatedAt, p.UpdatedAt); err != nil {
		return mapError(err)
	}
	for _, team := range teams {
		for _, challenge := range challenges {
			item := competition.PreparationItem{
				ID: competition.PreparationItemID(p.CompetitionID, p.FrozenVersion, team.ID, challenge.ID), PreparationID: p.ID,
				TeamID: team.ID, ChallengeID: challenge.ID, Stage: competition.StagePending,
				Version: 1, CreatedAt: p.CreatedAt, UpdatedAt: p.CreatedAt,
			}
			if allocateAttempts {
				sandboxID, err := competition.PreparationAttemptSandboxID(p.ID, item.ID, 1)
				if err != nil {
					return err
				}
				item.SandboxID = sandboxID
				item.SandboxGeneration = 1
				item.Attempt = 1
				item.Stage = competition.StageProvisioning
			}
			if _, err := tx.Exec(ctx, `INSERT INTO preparation_items(id,preparation_id,team_id,challenge_id,sandbox_id,sandbox_generation,stage,attempt,version,created_at,updated_at) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,0),$7,$8,$9,$10,$11)`, item.ID, p.ID, item.TeamID, item.ChallengeID, item.SandboxID, item.SandboxGeneration, item.Stage, item.Attempt, item.Version, item.CreatedAt, item.UpdatedAt); err != nil {
				return mapError(err)
			}
			if allocateAttempts {
				if err := s.insertPreparationAttemptTx(ctx, tx, p, item, challenge); err != nil {
					return err
				}
			}
			payload, err := json.Marshal(map[string]any{"competition_id": p.CompetitionID, "preparation_id": p.ID, "item_id": item.ID, "attempt": item.Attempt})
			if err != nil {
				return err
			}
			jobKey := "competition_prepare:" + item.ID
			if allocateAttempts {
				jobKey = fmt.Sprintf("%s:%d", jobKey, item.Attempt)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'prepare_competition_item',$2,$3)`, jobKey, payload, p.CreatedAt); err != nil {
				return mapError(err)
			}
		}
	}
	return nil
}

func (s *Store) insertPreparationAttemptTx(ctx context.Context, tx pgx.Tx, p competition.Preparation, item competition.PreparationItem, challenge competition.Challenge) error {
	if item.SandboxID == "" || item.SandboxGeneration < 1 || item.Attempt < 1 || challenge.RevisionID == "" {
		return competition.ErrInvalidPreparationItem
	}
	revision, err := scanRevision(tx.QueryRow(ctx, `
		SELECT id,scenario_id,provider,source,digest,content,created_at,bundle_digest,bundle_ref,bundle_size,manifest_version
		FROM scenario_revisions WHERE id=$1`, challenge.RevisionID))
	if err != nil {
		return fmt.Errorf("load preparation revision %q: %w", challenge.RevisionID, err)
	}
	box, err := sandbox.NewSandboxForRevision(item.SandboxID, revision)
	if err != nil {
		return err
	}
	if box.Generation() != item.SandboxGeneration {
		return competition.ErrInvalidPreparationItem
	}
	if err := insertSandbox(ctx, tx, box); err != nil {
		return fmt.Errorf("create attempt sandbox %q: %w", box.ID(), mapError(err))
	}
	if _, err := s.allocateNetworkLease(ctx, tx, box); err != nil {
		return fmt.Errorf("allocate attempt network %q: %w", box.ID(), err)
	}
	eventPayload, err := json.Marshal(map[string]any{"revision_id": box.RevisionID(), "generation": box.Generation()})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO domain_events(id,event_type,aggregate_id,aggregate_type,occurred_at,payload) VALUES($1,$2,$3,'sandbox',$4,$5)`, randomID(), sandbox.EventSandboxProvisionRequested, box.ID(), box.CreatedAt().UTC(), eventPayload); err != nil {
		return fmt.Errorf("create attempt sandbox event: %w", mapError(err))
	}
	provisionPayload, err := json.Marshal(sandbox.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'provision_sandbox',$2,$3)`, fmt.Sprintf("provision:%s:%d", box.ID(), box.Generation()), provisionPayload, box.CreatedAt().UTC()); err != nil {
		return fmt.Errorf("create attempt provision intent: %w", mapError(err))
	}
	attemptID := fmt.Sprintf("%s/attempt-%d", item.ID, item.Attempt)
	if _, err := tx.Exec(ctx, `INSERT INTO preparation_attempts(id,preparation_item_id,attempt,sandbox_id,sandbox_generation,state,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, attemptID, item.ID, item.Attempt, box.ID(), box.Generation(), item.Stage, item.UpdatedAt); err != nil {
		return fmt.Errorf("create preparation attempt: %w", mapError(err))
	}
	if _, err := tx.Exec(ctx, `INSERT INTO preparation_cleanup_targets(id,preparation_id,preparation_item_id,attempt_id,sandbox_id,sandbox_generation,state,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,'pending',$7,$7)`, "cleanup:"+attemptID, p.ID, item.ID, attemptID, box.ID(), box.Generation(), item.UpdatedAt); err != nil {
		return fmt.Errorf("create preparation cleanup target: %w", mapError(err))
	}
	return nil
}

func (s *Store) GetPreparation(ctx context.Context, id string) (competition.Preparation, error) {
	var p competition.Preparation
	err := s.pool.QueryRow(ctx, `SELECT id,competition_id,frozen_version,state,version,preflight_id,expected_items,created_at,updated_at FROM preparations WHERE id=$1`, id).Scan(&p.ID, &p.CompetitionID, &p.FrozenVersion, &p.State, &p.Version, &p.PreflightID, &p.ExpectedItems, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, sandbox.ErrNotFound
	}
	return p, mapError(err)
}

func (s *Store) UpdatePreparation(ctx context.Context, p competition.Preparation, expected int64) error {
	if p.ID == "" || p.CompetitionID == "" || p.Version != expected+1 || p.UpdatedAt.IsZero() {
		return competition.ErrInvalidPreparation
	}
	tag, err := s.pool.Exec(ctx, `UPDATE preparations SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5`, p.State, p.Version, p.UpdatedAt, p.ID, expected)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return nil
}

func (s *Store) ListPreparationItems(ctx context.Context, preparationID string) ([]competition.PreparationItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,preparation_id,team_id,challenge_id,COALESCE(sandbox_id,''),COALESCE(sandbox_generation,0),stage,COALESCE(failure_class,''),COALESCE(failure_message,''),attempt,version,created_at,updated_at FROM preparation_items WHERE preparation_id=$1 ORDER BY id`, preparationID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []competition.PreparationItem
	for rows.Next() {
		var i competition.PreparationItem
		if err := rows.Scan(&i.ID, &i.PreparationID, &i.TeamID, &i.ChallengeID, &i.SandboxID, &i.SandboxGeneration, &i.Stage, &i.FailureClass, &i.FailureMessage, &i.Attempt, &i.Version, &i.CreatedAt, &i.UpdatedAt); err != nil {
			return nil, mapError(err)
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (s *Store) UpdatePreparationItem(ctx context.Context, item competition.PreparationItem, expected int64) error {
	if item.ID == "" || item.Version != expected+1 {
		return competition.ErrInvalidPreparationItem
	}
	if item.SandboxID != "" && (item.Attempt < 1 || item.SandboxGeneration < 1) {
		return competition.ErrInvalidPreparationItem
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var previousSandbox string
	var previousAttempt int
	var preparationState competition.PreparationState
	if err := tx.QueryRow(ctx, `SELECT p.state FROM preparations p JOIN preparation_items i ON i.preparation_id=p.id WHERE i.id=$1 FOR UPDATE`, item.ID).Scan(&preparationState); err != nil {
		return mapError(err)
	}
	if preparationState != competition.PreparationRunning {
		return sandbox.ErrConflict
	}
	if err := tx.QueryRow(ctx, `SELECT COALESCE(sandbox_id,''),attempt FROM preparation_items WHERE id=$1 AND version=$2 FOR UPDATE`, item.ID, expected).Scan(&previousSandbox, &previousAttempt); err != nil {
		return mapError(err)
	}
	tag, err := tx.Exec(ctx, `UPDATE preparation_items SET sandbox_id=NULLIF($1,''),sandbox_generation=NULLIF($2,0),stage=$3,failure_class=NULLIF($4,''),failure_message=NULLIF($5,''),attempt=$6,version=$7,updated_at=$8 WHERE id=$9 AND version=$10`, item.SandboxID, item.SandboxGeneration, item.Stage, item.FailureClass, item.FailureMessage, item.Attempt, item.Version, item.UpdatedAt, item.ID, expected)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	if item.SandboxID != "" && (previousSandbox != item.SandboxID || previousAttempt != item.Attempt) {
		attemptID := fmt.Sprintf("%s/attempt-%d", item.ID, item.Attempt)
		if _, err := tx.Exec(ctx, `INSERT INTO preparation_attempts(id,preparation_item_id,attempt,sandbox_id,sandbox_generation,state,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, attemptID, item.ID, item.Attempt, item.SandboxID, item.SandboxGeneration, item.Stage, item.UpdatedAt); err != nil {
			return mapError(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE preparation_attempts SET retired_at=$1 WHERE preparation_item_id=$2 AND attempt < $3 AND retired_at IS NULL`, item.UpdatedAt, item.ID, item.Attempt); err != nil {
			return mapError(err)
		}
	}
	if item.SandboxID != "" {
		tag, err := tx.Exec(ctx, `UPDATE preparation_attempts SET state=$1 WHERE preparation_item_id=$2 AND attempt=$3 AND sandbox_id=$4 AND sandbox_generation=$5`, item.Stage, item.ID, item.Attempt, item.SandboxID, item.SandboxGeneration)
		if err != nil {
			return mapError(err)
		}
		if tag.RowsAffected() != 1 {
			return sandbox.ErrConflict
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) RequestPreparationReplacement(ctx context.Context, competitionID, preparationID, itemID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var competitionState competition.CompetitionState
	if err := tx.QueryRow(ctx, `SELECT state FROM competitions WHERE id=$1 FOR UPDATE`, competitionID).Scan(&competitionState); err != nil {
		return mapError(err)
	}
	if competitionState != competition.CompetitionPreparing {
		return sandbox.ErrConflict
	}
	var preparationState competition.PreparationState
	if err := tx.QueryRow(ctx, `SELECT state FROM preparations WHERE id=$1 AND competition_id=$2 FOR UPDATE`, preparationID, competitionID).Scan(&preparationState); err != nil {
		return mapError(err)
	}
	if preparationState != competition.PreparationRunning {
		return sandbox.ErrConflict
	}
	var stage competition.PreparationStage
	var attempt int
	if err := tx.QueryRow(ctx, `SELECT stage,attempt FROM preparation_items WHERE id=$1 AND preparation_id=$2 FOR UPDATE`, itemID, preparationID).Scan(&stage, &attempt); err != nil {
		return mapError(err)
	}
	if stage != competition.StageFailed {
		return sandbox.ErrConflict
	}
	payload, err := json.Marshal(map[string]any{"competition_id": competitionID, "preparation_id": preparationID, "item_id": itemID, "attempt": attempt + 1})
	if err != nil {
		return err
	}
	key := fmt.Sprintf("competition_replace:%s:%d", itemID, attempt+1)
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'replace_competition_item',$2,now()) ON CONFLICT (job_key) DO NOTHING`, key, payload); err != nil {
		return mapError(err)
	}
	return tx.Commit(ctx)
}

// AllocatePreparationReplacement is the ownership handoff after CyberField's
// generic destroy state and network lease prove the previous attempt is gone.
// Exhaustive provider and Ingress residue proof belongs to the later terminal
// cleanup workflow. The new Sandbox, address lease, attempt, cleanup target,
// and both job intents become visible in one commit; no provider worker can
// observe a partially owned attempt.
func (s *Store) AllocatePreparationReplacement(ctx context.Context, requested competition.PreparationItem, expected int64) (competition.PreparationItem, error) {
	if requested.ID == "" || requested.PreparationID == "" || requested.Stage != competition.StageFailed || requested.SandboxID == "" || requested.SandboxGeneration < 1 || requested.Attempt < 1 || requested.Version != expected {
		return competition.PreparationItem{}, competition.ErrInvalidPreparationItem
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return competition.PreparationItem{}, err
	}
	defer tx.Rollback(ctx)

	var current competition.PreparationItem
	var p competition.Preparation
	var revisionID string
	err = tx.QueryRow(ctx, `SELECT
		pi.id,pi.preparation_id,pi.team_id,pi.challenge_id,COALESCE(pi.sandbox_id,''),COALESCE(pi.sandbox_generation,0),pi.stage,
		COALESCE(pi.failure_class,''),COALESCE(pi.failure_message,''),pi.attempt,pi.version,pi.created_at,pi.updated_at,
		p.id,p.competition_id,p.frozen_version,p.state,p.version,p.preflight_id,p.expected_items,p.created_at,p.updated_at,
		cc.revision_id
		FROM preparation_items pi
		JOIN preparations p ON p.id=pi.preparation_id
		JOIN competition_challenges cc ON cc.competition_id=p.competition_id AND cc.challenge_id=pi.challenge_id
		WHERE pi.id=$1 AND pi.preparation_id=$2
		FOR UPDATE OF pi,p`, requested.ID, requested.PreparationID).Scan(
		&current.ID, &current.PreparationID, &current.TeamID, &current.ChallengeID, &current.SandboxID, &current.SandboxGeneration, &current.Stage,
		&current.FailureClass, &current.FailureMessage, &current.Attempt, &current.Version, &current.CreatedAt, &current.UpdatedAt,
		&p.ID, &p.CompetitionID, &p.FrozenVersion, &p.State, &p.Version, &p.PreflightID, &p.ExpectedItems, &p.CreatedAt, &p.UpdatedAt,
		&revisionID,
	)
	if err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if p.State != competition.PreparationRunning || current.Version != expected || current.Stage != competition.StageFailed ||
		current.SandboxID != requested.SandboxID || current.SandboxGeneration != requested.SandboxGeneration || current.Attempt != requested.Attempt {
		return competition.PreparationItem{}, sandbox.ErrConflict
	}
	var oldSandboxState sandbox.SandboxState
	if err := tx.QueryRow(ctx, `SELECT state FROM sandboxes WHERE id=$1`, current.SandboxID).Scan(&oldSandboxState); err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	var oldLeaseState sandbox.NetworkLeaseState
	if err := tx.QueryRow(ctx, `SELECT state FROM network_leases WHERE sandbox_id=$1 AND generation=$2`, current.SandboxID, current.SandboxGeneration).Scan(&oldLeaseState); err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if oldSandboxState != sandbox.SandboxDestroyed || (oldLeaseState != sandbox.NetworkLeaseCooling && oldLeaseState != sandbox.NetworkLeaseReusable) {
		return competition.PreparationItem{}, sandbox.ErrConflict
	}

	now := time.Now().UTC()
	oldAttemptID := fmt.Sprintf("%s/attempt-%d", current.ID, current.Attempt)
	attemptTag, err := tx.Exec(ctx, `UPDATE preparation_attempts SET state=$1,retired_at=$2 WHERE id=$3 AND preparation_item_id=$4 AND sandbox_id=$5 AND sandbox_generation=$6 AND retired_at IS NULL`, competition.StageDestroyed, now, oldAttemptID, current.ID, current.SandboxID, current.SandboxGeneration)
	if err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if attemptTag.RowsAffected() != 1 {
		return competition.PreparationItem{}, sandbox.ErrConflict
	}
	cleanupTag, err := tx.Exec(ctx, `UPDATE preparation_cleanup_targets SET state='cleaned',updated_at=$1,completed_at=$1 WHERE attempt_id=$2 AND preparation_item_id=$3 AND sandbox_id=$4 AND sandbox_generation=$5 AND state IN ('pending','cleaning','blocked')`, now, oldAttemptID, current.ID, current.SandboxID, current.SandboxGeneration)
	if err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if cleanupTag.RowsAffected() != 1 {
		return competition.PreparationItem{}, sandbox.ErrConflict
	}

	current.Attempt++
	current.SandboxID, err = competition.PreparationAttemptSandboxID(p.ID, current.ID, current.Attempt)
	if err != nil {
		return competition.PreparationItem{}, err
	}
	current.SandboxGeneration = 1
	current.Stage = competition.StageProvisioning
	current.FailureClass = ""
	current.FailureMessage = ""
	current.Version++
	current.UpdatedAt = now
	tag, err := tx.Exec(ctx, `UPDATE preparation_items SET sandbox_id=$1,sandbox_generation=$2,stage=$3,failure_class=NULL,failure_message=NULL,attempt=$4,version=$5,updated_at=$6 WHERE id=$7 AND version=$8 AND stage=$9`, current.SandboxID, current.SandboxGeneration, current.Stage, current.Attempt, current.Version, current.UpdatedAt, current.ID, expected, competition.StageFailed)
	if err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return competition.PreparationItem{}, sandbox.ErrConflict
	}
	if err := s.insertPreparationAttemptTx(ctx, tx, p, current, competition.Challenge{ID: current.ChallengeID, RevisionID: revisionID}); err != nil {
		return competition.PreparationItem{}, err
	}
	payload, err := json.Marshal(map[string]any{"competition_id": p.CompetitionID, "preparation_id": p.ID, "item_id": current.ID, "attempt": current.Attempt})
	if err != nil {
		return competition.PreparationItem{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'prepare_competition_item',$2,$3)`, fmt.Sprintf("competition_prepare:%s:%d", current.ID, current.Attempt), payload, now); err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.PreparationItem{}, mapError(err)
	}
	return current, nil
}

func (s *Store) CommitPreparationReady(ctx context.Context, p competition.Preparation, c competition.Competition, expectedCompetitionVersion int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if c.Version != expectedCompetitionVersion+1 || p.State != competition.PreparationReady {
		return sandbox.ErrConflict
	}
	var currentVersion int64
	var currentState competition.CompetitionState
	if err = tx.QueryRow(ctx, `SELECT state,version FROM competitions WHERE id=$1 FOR UPDATE`, c.ID).Scan(&currentState, &currentVersion); err != nil {
		return mapError(err)
	}
	if currentVersion == c.Version && currentState == c.State {
		return verifyCommittedPreparation(ctx, tx, p, c)
	}
	if currentVersion != expectedCompetitionVersion {
		return sandbox.ErrConflict
	}
	if currentState != competition.CompetitionPreparing {
		return sandbox.ErrConflict
	}
	var preparationState competition.PreparationState
	var preparationVersion int64
	if err = tx.QueryRow(ctx, `SELECT state,version FROM preparations WHERE id=$1 AND competition_id=$2 FOR UPDATE`, p.ID, c.ID).Scan(&preparationState, &preparationVersion); err != nil {
		return mapError(err)
	}
	if preparationVersion != p.Version-1 || preparationState != competition.PreparationRunning {
		return sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT id,team_id,challenge_id,sandbox_id,COALESCE(sandbox_generation,0),stage FROM preparation_items WHERE preparation_id=$1 FOR UPDATE`, p.ID)
	if err != nil {
		return mapError(err)
	}
	type item struct {
		id, team, challenge, sandbox string
		generation                   int64
		stage                        competition.PreparationStage
	}
	var items []item
	for rows.Next() {
		var i item
		if err := rows.Scan(&i.id, &i.team, &i.challenge, &i.sandbox, &i.generation, &i.stage); err != nil {
			rows.Close()
			return err
		}
		items = append(items, i)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapError(err)
	}
	if len(items) != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	for _, i := range items {
		if i.stage != competition.StageReady || i.sandbox == "" || i.generation < 1 {
			return sandbox.ErrConflict
		}
		var state sandbox.SandboxState
		var generation int64
		if err := tx.QueryRow(ctx, `SELECT state,generation FROM sandboxes WHERE id=$1 FOR UPDATE`, i.sandbox).Scan(&state, &generation); err != nil {
			return mapError(err)
		}
		if state != sandbox.SandboxReady || generation != i.generation {
			return sandbox.ErrConflict
		}
		var canaryID string
		if err := tx.QueryRow(ctx, `SELECT id FROM generated_value_instances WHERE sandbox_id=$1 AND generation=$2 AND purpose='canary' AND state IN ('active','verified') ORDER BY created_at DESC LIMIT 1`, i.sandbox, i.generation).Scan(&canaryID); err != nil {
			return sandbox.ErrConflict
		}
		assignmentID := "assignment-" + i.id
		if _, err := tx.Exec(ctx, `INSERT INTO assignments(id,competition_id,preparation_id,team_id,challenge_id,sandbox_id,sandbox_generation,version) VALUES($1,$2,$3,$4,$5,$6,$7,1)`, assignmentID, c.ID, p.ID, i.team, i.challenge, i.sandbox, i.generation); err != nil {
			return mapError(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO canary_assignments(id,assignment_id,sandbox_id,generation,instance_id) VALUES($1,$2,$3,$4,$5)`, "canary-"+assignmentID, assignmentID, i.sandbox, i.generation, canaryID); err != nil {
			return mapError(err)
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE preparations SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5`, p.State, p.Version, p.UpdatedAt, p.ID, p.Version-1)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	tag, err = tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3 WHERE id=$4 AND version=$5`, c.State, c.Version, c.UpdatedAt, c.ID, expectedCompetitionVersion)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() != 1 {
		return sandbox.ErrConflict
	}
	return tx.Commit(ctx)
}

func verifyCommittedPreparation(ctx context.Context, tx pgx.Tx, p competition.Preparation, c competition.Competition) error {
	var state competition.PreparationState
	var version int64
	if err := tx.QueryRow(ctx, `SELECT state,version FROM preparations WHERE id=$1 AND competition_id=$2`, p.ID, c.ID).Scan(&state, &version); err != nil {
		return mapError(err)
	}
	if state != p.State || version != p.Version {
		return sandbox.ErrConflict
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE competition_id=$1 AND preparation_id=$2`, c.ID, p.ID).Scan(&count); err != nil {
		return mapError(err)
	}
	if count != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	var canaries int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM canary_assignments ca JOIN assignments a ON a.id=ca.assignment_id WHERE a.competition_id=$1 AND a.preparation_id=$2`, c.ID, p.ID).Scan(&canaries); err != nil {
		return mapError(err)
	}
	if canaries != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT pi.team_id,pi.challenge_id,pi.sandbox_id,pi.sandbox_generation,a.team_id,a.challenge_id,a.sandbox_id,a.sandbox_generation FROM preparation_items pi LEFT JOIN assignments a ON a.preparation_id=pi.preparation_id AND a.team_id=pi.team_id AND a.challenge_id=pi.challenge_id WHERE pi.preparation_id=$1`, p.ID)
	if err != nil {
		return mapError(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var expectedTeam, expectedChallenge, expectedSandbox, actualTeam, actualChallenge, actualSandbox string
		var expectedGeneration, actualGeneration int64
		if err := rows.Scan(&expectedTeam, &expectedChallenge, &expectedSandbox, &expectedGeneration, &actualTeam, &actualChallenge, &actualSandbox, &actualGeneration); err != nil {
			return mapError(err)
		}
		if expectedTeam != actualTeam || expectedChallenge != actualChallenge || expectedSandbox != actualSandbox || expectedGeneration != actualGeneration {
			return sandbox.ErrConflict
		}
		seen++
	}
	if err := rows.Err(); err != nil {
		return mapError(err)
	}
	if seen != p.ExpectedItems {
		return sandbox.ErrConflict
	}
	return nil
}
