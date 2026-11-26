package postgres

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CampaignRepository is the write half of the build use case: it commits a whole
// campaign — campaign, team and scenario snapshots, assignments, and flag instances —
// in one transaction. It is deliberately separate from Store (the reconcile
// assignment store) and Reader (the HTTP read path), the same way ScenarioStore
// is: committing a campaign is a different concern from converging assignments
// or projecting readiness.
type CampaignRepository struct {
	pool *pgxpool.Pool
	// invitationTTL bounds a new team's activation invitation; zero keeps configenv.DefaultInvitationTTL.
	invitationTTL time.Duration
}

// NewCampaignStore builds a CampaignRepository over an already-connected pool.
func NewCampaignRepository(pool *pgxpool.Pool) *CampaignRepository {
	return &CampaignRepository{pool: pool}
}

// WithInvitationTTL sets how long a new team's activation invitation stays valid; the campaign close still caps it.
func (s *CampaignRepository) WithInvitationTTL(ttl time.Duration) *CampaignRepository {
	s.invitationTTL = ttl
	return s
}

func (s *CampaignRepository) invitationSeconds() int64 {
	ttl := s.invitationTTL
	if ttl <= 0 {
		ttl = configenv.DefaultInvitationTTL
	}
	return int64(ttl / time.Second)
}

// Compile-time assertion that CampaignRepository satisfies the buildcampaign port.
var _ buildcampaign.CampaignStore = (*CampaignRepository)(nil)
var _ matches.Reader = (*CampaignRepository)(nil)

func (s *CampaignRepository) ListMatches(ctx context.Context, campaignID string) ([]matches.Match, error) {
	return listMatches(ctx, s.pool, campaignID)
}

// CommitCampaign inserts the campaign frame and its initial roster atomically.
// Replaying an existing ID is a no-op; roster edits use ReplaceScenarios so
// eligibility and the expected roster are checked under the campaign lock.
func (s *CampaignRepository) CommitCampaign(ctx context.Context, commit buildcampaign.CampaignCommit) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin campaign commit: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after a committed tx is a documented no-op

	c := commit.Campaign
	disclosure := c.Disclosure
	if disclosure == "" {
		disclosure = "low"
	}
	campaignTag, err := tx.Exec(ctx, `
		INSERT INTO campaigns (id, name, state, mode, disclosure, window_open_at, window_close_at, max_teams, reset_max, reset_cooldown_seconds)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO NOTHING
	`, c.ID, c.Name, string(c.State), string(c.Mode), disclosure, c.WindowOpenAt, c.WindowCloseAt, c.MaxTeams, c.ResetMax, c.ResetCooldownSeconds)
	if err != nil {
		return fmt.Errorf("postgres: insert campaign %s: %w", c.ID, err)
	}

	if campaignTag.RowsAffected() == 0 {
		return tx.Commit(ctx)
	}

	for _, team := range commit.Teams {
		if _, err := tx.Exec(ctx, `
			INSERT INTO campaign_teams (campaign_id, team_id, name)
			VALUES ($1, $2, $3)
			ON CONFLICT (campaign_id, team_id) DO NOTHING
		`, c.ID, team.ID, team.Name); err != nil {
			return fmt.Errorf("postgres: insert team %s: %w", team.ID, err)
		}
	}

	// Deletion locks revisions in ID order. Acquire the same order before
	// inserts take FK locks, while keeping the caller's display order below.
	revisionIDs := make([]string, 0, len(commit.Scenarios))
	for _, sc := range commit.Scenarios {
		revisionIDs = append(revisionIDs, sc.RevisionID)
	}
	if _, err := queryRevisionIDs(ctx, tx, `SELECT revision_id FROM scenarios
		WHERE revision_id = ANY($1) ORDER BY revision_id FOR KEY SHARE`, revisionIDs); err != nil {
		return fmt.Errorf("postgres: lock campaign scenarios: %w", err)
	}

	for ordinal, sc := range commit.Scenarios {
		if _, err := tx.Exec(ctx, `
			INSERT INTO campaign_scenarios (campaign_id, revision_id, display_name, ordinal)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (campaign_id, revision_id) DO NOTHING
		`, c.ID, sc.RevisionID, sc.DisplayName, ordinal); err != nil {
			return fmt.Errorf("postgres: insert scenario %s: %w", sc.RevisionID, err)
		}
	}

	for _, sc := range commit.Scenarios {
		if sc.Release != nil {
			if err := saveReleaseRule(ctx, tx, c.ID, sc.RevisionID, *sc.Release); err != nil {
				return err
			}
		}
	}
	if err := validateReleaseGraph(ctx, tx, c.ID); err != nil {
		return err
	}
	for _, ac := range commit.Assignments {
		a := ac.Assignment
		flagsJSON, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return err
		}
		assignmentTag, err := tx.Exec(ctx, `
			INSERT INTO assignments
				(id, campaign_id, team_id, revision_id, sysbox_revision, canary_variable,
				 topology_name, inputs_digest, ready_deadline_at, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`,
			a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.RuntimeRevision,
			flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active,
		)
		if err != nil {
			return fmt.Errorf("postgres: insert assignment %s: %w", a.ID, err)
		}

		// A scenario that declared no flags has no canary rows: there is no
		// variable to inject and no value to verify, so an empty-key row would
		// be a lie the verify-flag search would have to ignore.
		if err := persistOffensiveMatch(ctx, tx, a); err != nil {
			return err
		}
		if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
			return err
		}
		for _, cc := range ac.FlagInstances {
			if !cc.IsCurrent(a.ID, a.Generation, cc.ObjectiveKey) {
				return fmt.Errorf("invalid assignment flag instance")
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flag_instances (assignment_id, generation, objective_key, derivation_version, digest)
				VALUES ($1, $4, $2, 'generation-v1', $3)
				ON CONFLICT (assignment_id, generation, objective_key) DO NOTHING
			`, a.ID, cc.ObjectiveKey, string(cc.Digest), a.Generation); err != nil {
				return fmt.Errorf("postgres: insert canary for assignment %s: %w", a.ID, err)
			}
		}
		if assignmentTag.RowsAffected() > 0 {
			if err := appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: a.ID, OccurredAt: time.Now(), Actor: "gateway", FromPhase: "none", ToPhase: "queued", Reason: "enrolled"}); err != nil {
				return err
			}
		}
	}

	if err := validateReleaseMembership(ctx, tx, c.ID); err != nil {
		return err
	}
	for _, ac := range commit.Assignments {
		if err := requireRelease(ctx, tx, ac.Assignment.ID); err != nil {
			var locked *release.Locked
			if !errors.As(err, &locked) {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, ac.Assignment.ID); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit campaign %s: %w", c.ID, err)
	}
	return nil
}

// AddTeam inserts one team and its assignments + flag instances in one transaction,
// idempotently, under the campaign capacity/lifecycle lock.
func (s *CampaignRepository) AddTeam(ctx context.Context, campaignID string, team buildcampaign.TeamSnapshot, assignments []buildcampaign.AssignmentCommit) (buildcampaign.AddTeamResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return buildcampaign.AddTeamResult{}, fmt.Errorf("postgres: begin add team: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	// Campaign lock precedes team/assignment locks and serializes capacity with
	// concurrent enrollment and campaign closure. Retry of the same team is free.
	var state, mode string
	var maxTeams int
	var windowClose time.Time
	var codeHash string
	if err := tx.QueryRow(ctx, `SELECT state,mode,max_teams,window_close_at,COALESCE(access_code_hash,'') FROM campaigns WHERE id=$1 FOR UPDATE`, campaignID).Scan(&state, &mode, &maxTeams, &windowClose, &codeHash); err != nil {
		return buildcampaign.AddTeamResult{}, err
	}
	if !(campaign.Campaign{State: campaign.State(state), WindowCloseAt: windowClose}).AcceptsEnrollment(time.Now()) {
		reason := "比赛报名已结束"
		if state == "draft" && windowClose.After(time.Now()) {
			reason = "比赛尚未确认，暂未开放报名"
		}
		return buildcampaign.AddTeamResult{}, buildcampaign.Invalid(reason)
	}
	if team.RequestKey != "" {
		var existing, digest string
		err = tx.QueryRow(ctx, `SELECT team_id,request_digest FROM team_creation_requests WHERE campaign_id=$1 AND request_key=$2`, campaignID, team.RequestKey).Scan(&existing, &digest)
		if err == nil {
			if digest != team.RequestDigest {
				return buildcampaign.AddTeamResult{}, buildcampaign.Invalid("同一请求标识对应不同队伍资料")
			}
			return buildcampaign.AddTeamResult{TeamID: existing}, tx.Commit(ctx)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return buildcampaign.AddTeamResult{}, err
		}
	}
	if team.MemberUserID != "" {
		var status string
		if err := tx.QueryRow(ctx, `SELECT status FROM users WHERE id=$1 FOR SHARE`, team.MemberUserID).Scan(&status); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if status != "approved" {
			return buildcampaign.AddTeamResult{}, buildcampaign.ErrInvalidCampaign
		}
		var existingTeam string
		err := tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND member_user_id=$2`, campaignID, team.MemberUserID).Scan(&existingTeam)
		if err == nil {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND team_id=$2`, campaignID, existingTeam).Scan(&n); err != nil {
				return buildcampaign.AddTeamResult{}, err
			}
			return buildcampaign.AddTeamResult{TeamID: existingTeam, AssignmentCount: n}, tx.Commit(ctx)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return buildcampaign.AddTeamResult{}, err
		}
		if codeHash == "" || team.AccessCodeHash == "" || subtle.ConstantTimeCompare([]byte(codeHash), []byte(team.AccessCodeHash)) != 1 {
			return buildcampaign.AddTeamResult{}, buildcampaign.ErrInvalidCampaign
		}
	}
	var exists bool
	var count int
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2), (SELECT count(*) FROM campaign_teams WHERE campaign_id=$1)`, campaignID, team.ID).Scan(&exists, &count); err != nil {
		return buildcampaign.AddTeamResult{}, err
	}
	if !exists && maxTeams > 0 && count >= maxTeams {
		return buildcampaign.AddTeamResult{}, buildcampaign.ErrTeamLimit
	}
	for _, ac := range assignments {
		if ac.Assignment.CampaignID != campaignID || ac.Assignment.TeamID != team.ID {
			return buildcampaign.AddTeamResult{}, fmt.Errorf("%w: enrollment assignment ownership mismatch", buildcampaign.ErrInvalidCampaign)
		}
	}
	if exists && team.InvitationHash != "" {
		return buildcampaign.AddTeamResult{}, buildcampaign.Invalid("队伍 ID 冲突，请重新提交")
	}
	if exists {
		var member *string
		if err := tx.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, campaignID, team.ID).Scan(&member); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if team.MemberUserID != "" && (member == nil || *member != team.MemberUserID) {
			return buildcampaign.AddTeamResult{}, buildcampaign.ErrInvalidCampaign
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND team_id=$2`, campaignID, team.ID).Scan(&n); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		return buildcampaign.AddTeamResult{TeamID: team.ID, AssignmentCount: n}, tx.Commit(ctx)
	}

	// Inputs were derived before this lock. A concurrent roster edit must not
	// enroll an offensive team with only part of the current roster.
	if mode == "offensive" {
		rows, err := tx.Query(ctx, `SELECT revision_id FROM campaign_scenarios WHERE campaign_id=$1 AND retired_at IS NULL ORDER BY ordinal`, campaignID)
		if err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		index := 0
		valid := true
		for rows.Next() {
			var revision string
			if err := rows.Scan(&revision); err != nil {
				rows.Close()
				return buildcampaign.AddTeamResult{}, err
			}
			if index >= len(assignments) || assignments[index].Assignment.ScenarioRevisionID != revision {
				valid = false
			}
			index++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if !valid || index != len(assignments) || index == 0 {
			return buildcampaign.AddTeamResult{}, buildcampaign.ErrScenariosFrozen
		}
	}

	if team.InvitationHash != "" {
		if err = tx.QueryRow(ctx, `INSERT INTO users(name,role,status,activated_at) VALUES($1,'contestant','approved',NULL) RETURNING id`, team.Name).Scan(&team.MemberUserID); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO campaign_teams (campaign_id, team_id, name, invited_student_id, invited_issuer, member_user_id)
		VALUES ($1, $2, $3, NULLIF($4,''), NULLIF($5,''),
		    COALESCE($6::uuid,(SELECT user_id FROM oidc_identities WHERE issuer=$5 AND student_id=$4)))
		ON CONFLICT (campaign_id, team_id) DO NOTHING
	`, campaignID, team.ID, team.Name, team.StudentID, team.Issuer, nullableUserID(team.MemberUserID)); err != nil {
		return buildcampaign.AddTeamResult{}, fmt.Errorf("postgres: insert team %s: %w", team.ID, err)
	}
	if team.InvitationHash != "" {
		if _, err = tx.Exec(ctx, `UPDATE campaign_teams SET contact_email=$3 WHERE campaign_id=$1 AND team_id=$2`, campaignID, team.ID, team.ContactEmail); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO team_invitations(digest,campaign_id,team_id,expires_at) VALUES($1,$2,$3,LEAST(now()+make_interval(secs => $5),$4))`, team.InvitationHash, campaignID, team.ID, windowClose, s.invitationSeconds()); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO team_creation_requests(campaign_id,request_key,request_digest,team_id) VALUES($1,$2,$3,$4)`, campaignID, team.RequestKey, team.RequestDigest, team.ID); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
	}
	for _, ac := range assignments {
		a := ac.Assignment
		flagsJSON, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO assignments
				(id, campaign_id, team_id, revision_id, sysbox_revision, canary_variable,
				 topology_name, inputs_digest, ready_deadline_at, active)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`,
			a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.RuntimeRevision,
			flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active,
		); err != nil {
			return buildcampaign.AddTeamResult{}, fmt.Errorf("postgres: insert assignment %s: %w", a.ID, err)
		}

		if err := persistOffensiveMatch(ctx, tx, a); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
			return buildcampaign.AddTeamResult{}, err
		}
		for _, cc := range ac.FlagInstances {
			if !cc.IsCurrent(a.ID, a.Generation, cc.ObjectiveKey) {
				return buildcampaign.AddTeamResult{}, fmt.Errorf("invalid assignment flag instance")
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO flag_instances (assignment_id, generation, objective_key, derivation_version, digest)
				VALUES ($1, $4, $2, 'generation-v1', $3)
				ON CONFLICT (assignment_id, generation, objective_key) DO NOTHING
			`, a.ID, cc.ObjectiveKey, string(cc.Digest), a.Generation); err != nil {
				return buildcampaign.AddTeamResult{}, fmt.Errorf("postgres: insert canary for assignment %s: %w", a.ID, err)
			}
		}
		if !exists {
			if err := appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: a.ID, OccurredAt: time.Now(), Actor: "gateway", FromPhase: "none", ToPhase: "queued", Reason: "enrolled"}); err != nil {
				return buildcampaign.AddTeamResult{}, err
			}
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return buildcampaign.AddTeamResult{}, fmt.Errorf("postgres: commit add team %s: %w", team.ID, err)
	}
	return buildcampaign.AddTeamResult{TeamID: team.ID, AssignmentCount: len(assignments), Created: true}, nil
}

func nullableUserID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

// TeamState returns the campaign's team cap, current team count, and window
// close. A missing campaign surfaces as query.ErrNotFound.
func (s *CampaignRepository) TeamState(ctx context.Context, campaignID string) (buildcampaign.TeamState, error) {
	var state buildcampaign.TeamState
	err := s.pool.QueryRow(ctx, `
		SELECT max_active_per_team, mode, window_close_at
		FROM campaigns
		WHERE id = $1
	`, campaignID).Scan(&state.MaxActivePerTeam, &state.Mode, &state.WindowCloseAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.TeamState{}, query.ErrNotFound
	}
	if err != nil {
		return buildcampaign.TeamState{}, fmt.Errorf("postgres: team state %s: %w", campaignID, err)
	}
	return state, nil
}

// ExistingTeamID resolves a roster identity to its stable internal team ID.
func (s *CampaignRepository) ExistingTeamID(ctx context.Context, campaignID, issuer, studentID string) (string, bool, error) {
	var teamID string
	err := s.pool.QueryRow(ctx, `
		SELECT team_id FROM campaign_teams
		WHERE campaign_id=$1 AND invited_issuer=$2 AND invited_student_id=$3
	`, campaignID, issuer, studentID).Scan(&teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("postgres: lookup external team %s: %w", studentID, err)
	}
	return teamID, true, nil
}

// ScenarioSnapshots returns the campaign's frozen scenario snapshots in
// presentation order.
func (s *CampaignRepository) ScenarioSnapshots(ctx context.Context, campaignID string) ([]buildcampaign.ScenarioSnapshot, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT revision_id, display_name
		FROM campaign_scenarios
		WHERE campaign_id = $1 AND retired_at IS NULL
		ORDER BY ordinal
	`, campaignID)
	if err != nil {
		return nil, fmt.Errorf("postgres: scenario snapshots %s: %w", campaignID, err)
	}
	defer rows.Close()

	var out []buildcampaign.ScenarioSnapshot
	for rows.Next() {
		var s buildcampaign.ScenarioSnapshot
		if err := rows.Scan(&s.RevisionID, &s.DisplayName); err != nil {
			return nil, fmt.Errorf("postgres: scan scenario snapshot: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate scenario snapshots: %w", err)
	}
	return out, nil
}
