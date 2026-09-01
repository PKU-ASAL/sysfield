package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) CreateTeam(ctx context.Context, team competition.Team) error {
	if team.ID == "" || team.Name == "" || len(team.TokenHash) != 32 {
		return competition.ErrInvalidCompetitionResource
	}
	return s.competitionMutation(ctx, team.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO teams(id,name,token_hash) VALUES($1,$2,$3)`, team.ID, team.Name, team.TokenHash)
		return mapError(err)
	})
}

func (s *Store) GetTeamByTokenHash(ctx context.Context, hash []byte) (competition.Team, error) {
	var t competition.Team
	err := s.pool.QueryRow(ctx, `SELECT id,name,token_hash FROM teams WHERE token_hash=$1`, hash).Scan(&t.ID, &t.Name, &t.TokenHash)
	if err == pgx.ErrNoRows {
		return t, sandbox.ErrNotFound
	}
	return t, mapError(err)
}

// UpdateTeamTokenHash atomically replaces a team's access token hash. The new
// token's plaintext is never persisted; callers return it to the requester once
// and then discard it. A missing team reports sandbox.ErrNotFound.
func (s *Store) UpdateTeamTokenHash(ctx context.Context, teamID string, hash []byte) error {
	if teamID == "" || len(hash) != 32 {
		return competition.ErrInvalidCompetitionResource
	}
	return s.competitionMutation(ctx, teamID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE teams SET token_hash=$1 WHERE id=$2`, hash, teamID)
		if err != nil {
			return mapError(err)
		}
		if tag.RowsAffected() == 0 {
			return sandbox.ErrNotFound
		}
		return nil
	})
}

func (s *Store) CreateChallenge(ctx context.Context, challenge competition.Challenge) error {
	if challenge.ID == "" || challenge.Name == "" || challenge.RevisionID == "" {
		return competition.ErrInvalidCompetitionResource
	}
	return s.competitionMutation(ctx, challenge.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO challenges(id,name,revision_id,preparation_lane) VALUES($1,$2,$3,$4)`, challenge.ID, challenge.Name, challenge.RevisionID, challenge.PreparationLane.Normalize())
		return mapError(err)
	})
}

func (s *Store) CreateAssignment(ctx context.Context, assignment competition.Assignment) error {
	if assignment.ID == "" || assignment.TeamID == "" || assignment.ChallengeID == "" || assignment.SandboxID == "" {
		return competition.ErrInvalidCompetitionResource
	}
	return s.competitionMutation(ctx, assignment.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO assignments(id,team_id,challenge_id,sandbox_id) VALUES($1,$2,$3,$4)`, assignment.ID, assignment.TeamID, assignment.ChallengeID, assignment.SandboxID)
		return mapError(err)
	})
}

func (s *Store) GetAssignment(ctx context.Context, id string) (competition.Assignment, error) {
	var a competition.Assignment
	err := s.pool.QueryRow(ctx, `SELECT id,team_id,challenge_id,sandbox_id,COALESCE(sandbox_generation,0),created_at FROM assignments WHERE id=$1`, id).Scan(&a.ID, &a.TeamID, &a.ChallengeID, &a.SandboxID, &a.SandboxGeneration, &a.CreatedAt)
	return a, mapError(err)
}

func (s *Store) ListAssignmentsByCompetition(ctx context.Context, competitionID string) ([]competition.Assignment, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,team_id,challenge_id,sandbox_id,COALESCE(sandbox_generation,0),created_at FROM assignments WHERE competition_id=$1 ORDER BY id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []competition.Assignment
	for rows.Next() {
		var a competition.Assignment
		if err := rows.Scan(&a.ID, &a.TeamID, &a.ChallengeID, &a.SandboxID, &a.SandboxGeneration, &a.CreatedAt); err != nil {
			return nil, mapError(err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// EndCompetitionWithAccessRevokes atomically fences the lifecycle version and
// records revoke intents for every live assignment lease. No revoke can be
// committed if the Competition transition loses its optimistic lock.
func (s *Store) EndCompetitionWithAccessRevokes(ctx context.Context, competitionID string, expectedVersion int64) (competition.Competition, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return competition.Competition{}, err
	}
	defer tx.Rollback(ctx)
	var c competition.Competition
	var frozen, opened, ended, retain *time.Time
	err = tx.QueryRow(ctx, `SELECT id,name,kind,state,version,created_at,updated_at,frozen_at,opened_at,ended_at,retain_until FROM competitions WHERE id=$1 FOR UPDATE`, competitionID).
		Scan(&c.ID, &c.Name, &c.Kind, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &frozen, &opened, &ended, &retain)
	if err == pgx.ErrNoRows {
		return c, sandbox.ErrNotFound
	}
	if err != nil {
		return c, mapError(err)
	}
	c.FrozenAt, c.OpenedAt, c.EndedAt, c.RetainUntil = frozen, opened, ended, retain
	if c.Version != expectedVersion || c.State != competition.CompetitionRunning {
		return c, sandbox.ErrConflict
	}
	now := time.Now().UTC()
	if err := c.End(now); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `UPDATE connections c
		SET state='revoking',version=c.version+1,updated_at=$2
		FROM assignments a
		WHERE c.assignment_id=a.id
		  AND a.competition_id=$1
		  AND c.state <> 'revoked'
		  AND (c.current_lease_id IS NOT NULL OR c.pending_lease_id IS NOT NULL)`, competitionID, now); err != nil {
		return c, mapError(err)
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT l.id FROM access_leases l JOIN assignments a ON a.sandbox_id=l.sandbox_id AND COALESCE(a.sandbox_generation,0)=l.sandbox_generation WHERE a.competition_id=$1 AND l.state IN ('active','configuring','revoking') ORDER BY l.id`, competitionID)
	if err != nil {
		return c, mapError(err)
	}
	var leaseIDs []string
	for rows.Next() {
		var leaseID string
		if err := rows.Scan(&leaseID); err != nil {
			rows.Close()
			return c, mapError(err)
		}
		leaseIDs = append(leaseIDs, leaseID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return c, mapError(err)
	}
	rows.Close()
	for _, leaseID := range leaseIDs {
		payload, err := json.Marshal(access.AccessJob{LeaseID: leaseID})
		if err != nil {
			return c, err
		}
		if _, err := tx.Exec(ctx, `UPDATE access_leases SET state='revoking',version=version+1,updated_at=$2 WHERE id=$1 AND state IN ('active','configuring','revoking')`, leaseID, now); err != nil {
			return c, mapError(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO job_intents(job_key,job_type,payload,created_at) VALUES($1,'access_revoke',$2,$3) ON CONFLICT (job_key) DO UPDATE SET payload=EXCLUDED.payload,created_at=EXCLUDED.created_at,claimed_until=NULL,claim_token=NULL,dispatched_at=NULL,failed_at=NULL,error=NULL`, "access_revoke:"+leaseID, payload, now); err != nil {
			return c, mapError(err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE competitions SET state=$1,version=$2,updated_at=$3,ended_at=$4,retain_until=$5 WHERE id=$6 AND version=$7`, c.State, c.Version, c.UpdatedAt, c.EndedAt, c.RetainUntil, c.ID, expectedVersion); err != nil {
		return c, mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.Competition{}, mapError(err)
	}
	return c, nil
}

func (s *Store) ListCompetitionSandboxIDs(ctx context.Context, competitionID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT sandbox_id FROM assignments WHERE competition_id=$1
		UNION
		SELECT pa.sandbox_id FROM preparation_attempts pa
		JOIN preparation_items pi ON pi.id=pa.preparation_item_id
		JOIN preparations p ON p.id=pi.preparation_id
		WHERE p.competition_id=$1
		ORDER BY sandbox_id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapError(rows.Err())
}

func (s *Store) ListCompetitionGeneratedValueIDs(ctx context.Context, competitionID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		WITH owned AS (
			SELECT sandbox_id, COALESCE(sandbox_generation, 0) AS generation
			FROM assignments WHERE competition_id=$1
			UNION
			SELECT pa.sandbox_id, pa.sandbox_generation
			FROM preparation_attempts pa
			JOIN preparation_items pi ON pi.id=pa.preparation_item_id
			JOIN preparations p ON p.id=pi.preparation_id
			WHERE p.competition_id=$1
		)
		SELECT DISTINCT v.id
		FROM generated_value_instances v
		JOIN owned o ON o.sandbox_id=v.sandbox_id AND o.generation=v.generation
		WHERE v.state <> 'retired'
		ORDER BY v.id`, competitionID)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapError(rows.Err())
}

func (s *Store) CompetitionSandboxesDestroyed(ctx context.Context, competitionID string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, mapError(err)
	}
	defer tx.Rollback(ctx)
	return competitionCleanupCompleteTx(ctx, tx, competitionID)
}

func (s *Store) GetCompetitionForAssignment(ctx context.Context, id string) (competition.Competition, error) {
	var c competition.Competition
	err := s.pool.QueryRow(ctx, `
		SELECT c.id,c.name,c.kind,c.state,c.version,c.created_at,c.updated_at,c.frozen_at,c.opened_at,c.ended_at,c.retain_until
		FROM assignments a JOIN competitions c ON c.id=a.competition_id WHERE a.id=$1`, id).
		Scan(&c.ID, &c.Name, &c.Kind, &c.State, &c.Version, &c.CreatedAt, &c.UpdatedAt, &c.FrozenAt, &c.OpenedAt, &c.EndedAt, &c.RetainUntil)
	if err == pgx.ErrNoRows {
		return c, sandbox.ErrNotFound
	}
	if err != nil {
		return c, mapError(err)
	}
	return c, c.Validate()
}

func (s *Store) GetAssignmentTarget(ctx context.Context, id string) (access.AssignmentTarget, error) {
	var target access.AssignmentTarget
	err := s.pool.QueryRow(ctx, `SELECT id,sandbox_id FROM assignments WHERE id=$1`, id).Scan(&target.ID, &target.SandboxID)
	return target, mapError(err)
}

func (s *Store) ListAssignments(ctx context.Context) ([]competition.Assignment, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,team_id,challenge_id,sandbox_id,COALESCE(sandbox_generation,0),created_at FROM assignments ORDER BY id`)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []competition.Assignment
	for rows.Next() {
		var a competition.Assignment
		if err := rows.Scan(&a.ID, &a.TeamID, &a.ChallengeID, &a.SandboxID, &a.SandboxGeneration, &a.CreatedAt); err != nil {
			return nil, mapError(err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) CreateConnection(ctx context.Context, c access.Connection) error {
	_, err := access.RehydrateConnection(c)
	if err != nil {
		return err
	}
	return s.competitionMutation(ctx, c.ID, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO connections(id,assignment_id,sandbox_id,current_lease_id,pending_lease_id,state,expires_at,version,created_at,updated_at) VALUES($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10)`, c.ID, c.AssignmentID, c.SandboxID, c.CurrentLeaseID, c.PendingLeaseID, c.State, c.ExpiresAt, c.Version, c.CreatedAt, c.UpdatedAt)
		return mapError(err)
	})
}

func (s *Store) GetConnection(ctx context.Context, id string) (access.Connection, error) {
	return scanConnection(s.pool.QueryRow(ctx, connectionSelect+` WHERE id=$1`, id))
}

func (s *Store) GetConnectionByAssignment(ctx context.Context, id string) (access.Connection, error) {
	return scanConnection(s.pool.QueryRow(ctx, connectionSelect+` WHERE assignment_id=$1`, id))
}

func (s *Store) UpdateConnection(ctx context.Context, c access.Connection, expected int64) error {
	if _, err := access.RehydrateConnection(c); err != nil {
		return err
	}
	return s.competitionMutation(ctx, c.ID, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE connections SET current_lease_id=NULLIF($1,''),pending_lease_id=NULLIF($2,''),state=$3,expires_at=$4,version=$5,updated_at=$6 WHERE id=$7 AND version=$8`, c.CurrentLeaseID, c.PendingLeaseID, c.State, c.ExpiresAt, c.Version, c.UpdatedAt, c.ID, expected)
		if err != nil {
			return mapError(err)
		}
		if tag.RowsAffected() == 0 {
			return sandbox.ErrConflict
		}
		return nil
	})
}

func (s *Store) PromoteConnectionWithLeaseRevoke(ctx context.Context, c access.Connection, expected int64, oldLeaseID string) error {
	if oldLeaseID == "" || oldLeaseID == c.CurrentLeaseID || c.State != access.ConnectionActive || c.CurrentLeaseID == "" || c.PendingLeaseID != "" {
		return sandbox.ErrConflict
	}
	if _, err := access.RehydrateConnection(c); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var replacementState access.AccessLeaseState
	if err = tx.QueryRow(ctx, `SELECT state FROM access_leases WHERE id=$1 FOR UPDATE`, c.CurrentLeaseID).Scan(&replacementState); err != nil {
		if err == pgx.ErrNoRows {
			return sandbox.ErrConflict
		}
		return mapError(err)
	}
	if replacementState != access.AccessActive {
		return sandbox.ErrConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE connections SET current_lease_id=$1,pending_lease_id=NULL,state=$2,expires_at=$3,version=$4,updated_at=$5 WHERE id=$6 AND version=$7 AND current_lease_id=$8 AND pending_lease_id=$1`, c.CurrentLeaseID, c.State, c.ExpiresAt, c.Version, c.UpdatedAt, c.ID, expected, oldLeaseID)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	if _, err = requestAccessLeaseRevokeTx(ctx, tx, oldLeaseID); err != nil {
		return err
	}
	if err = queueAccessProfileCleanupsTx(ctx, tx, oldLeaseID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ListConnections(ctx context.Context) ([]access.Connection, error) {
	rows, err := s.pool.Query(ctx, connectionSelect+` ORDER BY id`)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []access.Connection
	for rows.Next() {
		c, err := scanConnection(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ListConnectionsPage(ctx context.Context, afterID string, limit int) ([]access.Connection, error) {
	if limit < 1 {
		limit = 1000
	}
	rows, err := s.pool.Query(ctx, connectionSelect+` WHERE id>$1 ORDER BY id LIMIT $2`, afterID, limit)
	if err != nil {
		return nil, mapError(err)
	}
	defer rows.Close()
	var out []access.Connection
	for rows.Next() {
		connection, scanErr := scanConnection(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, connection)
	}
	return out, rows.Err()
}

func (s *Store) CompensateConnectionTimeout(ctx context.Context, c access.Connection, expected int64, pendingLeaseID string) error {
	if pendingLeaseID == "" || c.Version != expected+1 {
		return sandbox.ErrConflict
	}
	if _, err := access.RehydrateConnection(c); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE connections SET current_lease_id=NULLIF($1,''),pending_lease_id=NULLIF($2,''),state=$3,expires_at=$4,version=$5,updated_at=$6 WHERE id=$7 AND version=$8 AND pending_lease_id=$9`, c.CurrentLeaseID, c.PendingLeaseID, c.State, c.ExpiresAt, c.Version, c.UpdatedAt, c.ID, expected, pendingLeaseID)
	if err != nil {
		return mapError(err)
	}
	if tag.RowsAffected() == 0 {
		return sandbox.ErrConflict
	}
	if _, err = requestAccessLeaseRevokeTx(ctx, tx, pendingLeaseID); err != nil {
		return err
	}
	if err = queueAccessProfileCleanupsTx(ctx, tx, pendingLeaseID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func queueAccessProfileCleanupsTx(ctx context.Context, tx pgx.Tx, leaseID string) error {
	_, err := tx.Exec(ctx, `INSERT INTO access_profile_cleanups(secret_ref,lease_id)
		SELECT secret_ref,lease_id FROM access_profiles WHERE lease_id=$1 AND secret_ref IS NOT NULL
		ON CONFLICT (secret_ref) DO NOTHING`, leaseID)
	return mapError(err)
}

const connectionSelect = `SELECT id,assignment_id,sandbox_id,COALESCE(current_lease_id,''),COALESCE(pending_lease_id,''),state,expires_at,version,created_at,updated_at FROM connections`

type competitionScanner interface{ Scan(...any) error }

func scanConnection(row competitionScanner) (access.Connection, error) {
	var c access.Connection
	if err := row.Scan(&c.ID, &c.AssignmentID, &c.SandboxID, &c.CurrentLeaseID, &c.PendingLeaseID, &c.State, &c.ExpiresAt, &c.Version, &c.CreatedAt, &c.UpdatedAt); err != nil {
		if err == pgx.ErrNoRows {
			return c, sandbox.ErrNotFound
		}
		return c, mapError(err)
	}
	c.ExpiresAt = c.ExpiresAt.UTC()
	c.CreatedAt = c.CreatedAt.UTC()
	c.UpdatedAt = c.UpdatedAt.UTC()
	return access.RehydrateConnection(c)
}

func (s *Store) AppendAuditEvent(ctx context.Context, actorType, actorID, action, resourceType, resourceID string) error {
	if actorType == "" || actorID == "" || action == "" || resourceType == "" || resourceID == "" {
		return sandbox.ErrConflict
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO audit_events(actor_type,actor_id,action,resource_type,resource_id) VALUES($1,$2,$3,$4,$5)`, actorType, actorID, action, resourceType, resourceID)
	return mapError(err)
}

func (s *Store) competitionMutation(ctx context.Context, resourceID string, mutation func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := mutation(tx); err != nil {
		return err
	}
	if metadata, ok := competition.AuditMetadataFromContext(ctx); ok {
		if metadata.ResourceID == "" {
			metadata.ResourceID = resourceID
		}
		if metadata.ActorType == "" || metadata.ActorID == "" || metadata.Action == "" || metadata.ResourceType == "" || metadata.ResourceID == "" {
			return sandbox.ErrConflict
		}
		if _, err := tx.Exec(ctx, `INSERT INTO audit_events(actor_type,actor_id,action,resource_type,resource_id) VALUES($1,$2,$3,$4,$5)`, metadata.ActorType, metadata.ActorID, metadata.Action, metadata.ResourceType, metadata.ResourceID); err != nil {
			return mapError(err)
		}
	}
	return tx.Commit(ctx)
}

var _ competition.CompetitionRepository = (*Store)(nil)
var _ access.ConnectionPromotionStore = (*Store)(nil)
var _ access.ConnectionReconcileStore = (*Store)(nil)

// Compile-time proof that the store provides every capability the competition
// service asserts. A signature drift here fails the build instead of degrading
// to a runtime ErrInvalidCompetitionResource (and a 500) in production.
var _ competition.PreparationAbortQueryStore = (*Store)(nil)
var _ competition.PreparationReplacementRequester = (*Store)(nil)
var _ competition.CompetitionEndStore = (*Store)(nil)
var _ competition.CompetitionSandboxIDLister = (*Store)(nil)
var _ competition.CompetitionGeneratedValueIDLister = (*Store)(nil)
var _ competition.CompetitionArchiver = (*Store)(nil)
var _ competition.CompetitionSandboxDestroyedChecker = (*Store)(nil)
var _ competition.SandboxLookup = (*Store)(nil)
var _ sandbox.SandboxDestroyRequestStore = (*Store)(nil)
