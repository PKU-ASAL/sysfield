package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"time"
)

// persistOffensiveMatch is the sole pairing creation path used by enrollment.
// Blue/shared enrollment is enabled only when seat authorization and coordination
// replace the current team scope; this method never creates a second environment.
func persistOffensiveMatch(ctx context.Context, tx pgx.Tx, a campaign.Assignment) error {
	var mode string
	if err := tx.QueryRow(ctx, `SELECT mode FROM campaigns WHERE id=$1 FOR SHARE`, a.CampaignID).Scan(&mode); err != nil {
		return err
	}
	if mode != string(campaign.ModeOffensive) {
		return fmt.Errorf("shared pairing creation requires seat-aware enrollment")
	}
	id := "match-" + a.ID
	m := campaign.Match{ID: id, CampaignID: a.CampaignID, AssignmentID: a.ID, Finalized: true, Seats: []campaign.MatchSeat{{ID: id + "-red", CampaignID: a.CampaignID, TeamID: a.TeamID, Role: campaign.SeatRed}}}
	if err := m.Validate(campaign.ModeOffensive); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3) ON CONFLICT(id) DO NOTHING`, id, a.CampaignID, a.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if _, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'red')`, m.Seats[0].ID, id, a.CampaignID, a.TeamID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, id)
		return err
	}
	return nil
}

func (s *CampaignRepository) ListMatches(ctx context.Context, campaignID string) ([]campaign.Match, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id,m.campaign_id,m.assignment_id,m.finalized,s.id,s.team_id,s.role
 FROM matches m JOIN match_seats s ON s.match_id=m.id WHERE m.campaign_id=$1 ORDER BY m.id,s.role`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []campaign.Match{}
	for rows.Next() {
		var m campaign.Match
		var seat campaign.MatchSeat
		if err := rows.Scan(&m.ID, &m.CampaignID, &m.AssignmentID, &m.Finalized, &seat.ID, &seat.TeamID, &seat.Role); err != nil {
			return nil, err
		}
		seat.CampaignID = m.CampaignID
		if len(out) == 0 || out[len(out)-1].ID != m.ID {
			out = append(out, m)
		}
		out[len(out)-1].Seats = append(out[len(out)-1].Seats, seat)
	}
	return out, rows.Err()
}

func (s *CampaignRepository) CreateMatch(ctx context.Context, in buildcampaign.MatchInput, ac buildcampaign.AssignmentCommit) (buildcampaign.MatchResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return buildcampaign.MatchResult{}, err
	}
	defer tx.Rollback(ctx)
	result, err := s.createMatchTx(ctx, tx, in, ac)
	if err != nil {
		return buildcampaign.MatchResult{}, err
	}
	return result, tx.Commit(ctx)
}

func (s *CampaignRepository) CreatePairing(ctx context.Context, in buildcampaign.PairingInput, assignments []buildcampaign.AssignmentCommit) (buildcampaign.PairingResult, error) {
	if in.RedTeamID == "" || in.BlueTeamID == "" || in.RedTeamID == in.BlueTeamID || len(assignments) == 0 {
		return buildcampaign.PairingResult{}, buildcampaign.ErrInvalidCampaign
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return buildcampaign.PairingResult{}, err
	}
	defer tx.Rollback(ctx)
	var mode string
	if err := tx.QueryRow(ctx, `SELECT mode FROM campaigns WHERE id=$1 FOR UPDATE`, in.CampaignID).Scan(&mode); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	if mode != string(campaign.ModeAdversarial) {
		return buildcampaign.PairingResult{}, buildcampaign.ErrInvalidCampaign
	}
	result := buildcampaign.PairingResult{AssignmentIDs: make([]string, 0, len(assignments))}
	seen := make(map[string]bool, len(assignments))
	for _, ac := range assignments {
		a := ac.Assignment
		if a.CampaignID != in.CampaignID || a.TeamID != in.RedTeamID || a.RedTeamID != in.RedTeamID || a.BlueTeamID != in.BlueTeamID || a.ScenarioRevisionID == "" || seen[a.ScenarioRevisionID] {
			return buildcampaign.PairingResult{}, buildcampaign.ErrInvalidCampaign
		}
		seen[a.ScenarioRevisionID] = true
		_, err := s.createMatchTx(ctx, tx, buildcampaign.MatchInput{
			CampaignID: in.CampaignID, RevisionID: a.ScenarioRevisionID,
			RedTeamID: in.RedTeamID, BlueTeamID: in.BlueTeamID,
			ReadyDeadlineAt: a.ReadyDeadlineAt,
		}, ac)
		if err != nil {
			return buildcampaign.PairingResult{}, err
		}
		result.AssignmentIDs = append(result.AssignmentIDs, a.ID)
	}
	if err := tx.QueryRow(ctx, `SELECT match_group_id FROM match_group_environments WHERE assignment_id=$1`, result.AssignmentIDs[0]).Scan(&result.MatchGroupID); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	return result, tx.Commit(ctx)
}

func (s *CampaignRepository) createMatchTx(ctx context.Context, tx pgx.Tx, in buildcampaign.MatchInput, ac buildcampaign.AssignmentCommit) (buildcampaign.MatchResult, error) {
	var err error
	var mode, state string
	var maxActive int
	var closeAt time.Time
	if err := tx.QueryRow(ctx, `SELECT mode,state,window_close_at,max_active_per_team FROM campaigns WHERE id=$1 FOR UPDATE`, in.CampaignID).Scan(&mode, &state, &closeAt, &maxActive); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	if state != "committed" && state != "open" {
		return buildcampaign.MatchResult{}, fmt.Errorf("campaign is not accepting matches")
	}
	if in.ReadyDeadlineAt.IsZero() || in.ReadyDeadlineAt.After(closeAt) {
		in.ReadyDeadlineAt = closeAt
	}
	seats := []campaign.MatchSeat{{ID: "seat-" + ac.Assignment.ID + "-red", CampaignID: in.CampaignID, TeamID: in.RedTeamID, Role: campaign.SeatRed}}
	if in.BlueTeamID != "" {
		seats = append(seats, campaign.MatchSeat{ID: "seat-" + ac.Assignment.ID + "-blue", CampaignID: in.CampaignID, TeamID: in.BlueTeamID, Role: campaign.SeatBlue})
	}
	m := campaign.Match{ID: "match-" + ac.Assignment.ID, CampaignID: in.CampaignID, AssignmentID: ac.Assignment.ID, Finalized: true, Seats: seats}
	if err := m.Validate(campaign.Mode(mode)); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	var existingAssignment string
	var existingFinalized bool
	err = tx.QueryRow(ctx, `SELECT assignment_id,finalized FROM matches WHERE id=$1`, m.ID).Scan(&existingAssignment, &existingFinalized)
	if err == nil {
		if existingAssignment != m.AssignmentID || !existingFinalized {
			return buildcampaign.MatchResult{}, fmt.Errorf("match retry conflicts with existing assignment")
		}
		for _, seat := range seats {
			var gotTeam, gotRole string
			if err = tx.QueryRow(ctx, `SELECT team_id,role FROM match_seats WHERE id=$1`, seat.ID).Scan(&gotTeam, &gotRole); err != nil {
				return buildcampaign.MatchResult{}, err
			}
			if gotTeam != seat.TeamID || gotRole != string(seat.Role) {
				return buildcampaign.MatchResult{}, fmt.Errorf("match seat retry conflicts with existing ownership")
			}
		}
		return buildcampaign.MatchResult{MatchID: m.ID, AssignmentID: m.AssignmentID}, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.MatchResult{}, err
	}
	var occupied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM matches m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' JOIN assignments a ON a.id=m.assignment_id WHERE m.campaign_id=$1 AND seat.team_id=$2 AND (a.active OR EXISTS(SELECT 1 FROM reset_requests rr WHERE rr.assignment_id=a.id AND rr.status IN ('pending','running','rebuilding'))))`, in.CampaignID, in.RedTeamID).Scan(&occupied); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	a := ac.Assignment
	groupID := campaign.DeriveMatchGroupID(in.CampaignID, in.RedTeamID)
	if mode == string(campaign.ModeAdversarial) {
		groupID = campaign.DeriveMatchPairID(in.CampaignID, in.RedTeamID, in.BlueTeamID)
		var existingID string
		lookupErr := tx.QueryRow(ctx, `SELECT id FROM match_groups WHERE campaign_id=$1 AND red_team_id=$2 AND blue_team_id=$3 FOR UPDATE`, in.CampaignID, in.RedTeamID, in.BlueTeamID).Scan(&existingID)
		if lookupErr != nil && !errors.Is(lookupErr, pgx.ErrNoRows) {
			return buildcampaign.MatchResult{}, fmt.Errorf("lookup adversarial pairing: %w", lookupErr)
		}
		if lookupErr == nil {
			groupID = existingID
		}
	}
	var groupBlue string
	var hasGroupEnvironments bool
	err = tx.QueryRow(ctx, `SELECT COALESCE(g.blue_team_id,''), EXISTS(SELECT 1 FROM match_group_environments e WHERE e.match_group_id=g.id)
		FROM match_groups g WHERE g.id=$1 FOR UPDATE`, groupID).Scan(&groupBlue, &hasGroupEnvironments)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return buildcampaign.MatchResult{}, fmt.Errorf("inspect match group: %w", err)
	}
	if err == nil && hasGroupEnvironments && groupBlue != in.BlueTeamID {
		return buildcampaign.MatchResult{}, fmt.Errorf("match group blue seat conflicts with existing environments")
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO match_groups (id,campaign_id,red_team_id,blue_team_id,max_active_environments)
		VALUES ($1,$2,$3,NULLIF($4,''),$5)
		ON CONFLICT (id) DO UPDATE SET blue_team_id=EXCLUDED.blue_team_id
	`, groupID, in.CampaignID, in.RedTeamID, in.BlueTeamID, maxActive); err != nil {
		return buildcampaign.MatchResult{}, fmt.Errorf("ensure match group: %w", err)
	}
	// A participant may have several finalized assignments (one per scenario),
	// but only one may be active at a time. Queue later matches as inactive;
	// activation will acquire the participant scope before making them active.
	if occupied {
		a.Active = false
	}
	a.ReadyDeadlineAt = in.ReadyDeadlineAt
	flagsJSON, err := marshalFlags(a.CanaryFlags)
	if err != nil {
		return buildcampaign.MatchResult{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,sysbox_revision,canary_variable,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,$6,$7,$8,LEAST((SELECT window_close_at FROM campaigns WHERE id=$2),$9),$10) ON CONFLICT (id) DO NOTHING`, a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.SysboxRevision, flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3) ON CONFLICT (id) DO NOTHING`, m.ID, m.CampaignID, m.AssignmentID); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	for _, seat := range seats {
		if _, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5) ON CONFLICT(id) DO NOTHING`, seat.ID, m.ID, m.CampaignID, seat.TeamID, string(seat.Role)); err != nil {
			return buildcampaign.MatchResult{}, err
		}
	}
	for _, seat := range seats {
		var gotMatch, gotCampaign, gotTeam, gotRole string
		if err = tx.QueryRow(ctx, `SELECT match_id,campaign_id,team_id,role FROM match_seats WHERE id=$1`, seat.ID).Scan(&gotMatch, &gotCampaign, &gotTeam, &gotRole); err != nil {
			return buildcampaign.MatchResult{}, err
		}
		if gotMatch != m.ID || gotCampaign != m.CampaignID || gotTeam != seat.TeamID || gotRole != string(seat.Role) {
			return buildcampaign.MatchResult{}, fmt.Errorf("match seat retry conflicts with existing ownership")
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, m.ID); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	var ordinal int
	if err = tx.QueryRow(ctx, `SELECT ordinal FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`, in.CampaignID, in.RevisionID).Scan(&ordinal); err != nil {
		return buildcampaign.MatchResult{}, fmt.Errorf("scenario ordinal: %w", err)
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO match_group_environments (match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (assignment_id) DO NOTHING
	`, groupID, in.CampaignID, m.AssignmentID, in.RevisionID, ordinal); err != nil {
		return buildcampaign.MatchResult{}, fmt.Errorf("link match environment: %w", err)
	}
	if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
		return buildcampaign.MatchResult{}, err
	}
	for _, f := range ac.FlagInstances {
		if _, err = tx.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,$2,$3,$4,$5)`, a.ID, f.Generation, f.ObjectiveKey, f.DerivationVersion, f.Digest); err != nil {
			return buildcampaign.MatchResult{}, err
		}
	}
	return buildcampaign.MatchResult{MatchID: m.ID, AssignmentID: a.ID}, nil
}
