package postgres

import (
	"context"
	"fmt"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
)

// Enrollment creates one Match per offensive red team and links each scenario
// environment to it in the same transaction.
func persistOffensiveMatch(ctx context.Context, tx pgx.Tx, a campaign.Assignment) error {
	var mode string
	var maxActive, ordinal int
	if err := tx.QueryRow(ctx, `SELECT c.mode,c.max_active_per_team,cs.ordinal
		FROM campaigns c JOIN campaign_scenarios cs ON cs.campaign_id=c.id
		WHERE c.id=$1 AND cs.revision_id=$2`, a.CampaignID, a.ScenarioRevisionID).Scan(&mode, &maxActive, &ordinal); err != nil {
		return err
	}
	if mode != string(campaign.ModeOffensive) {
		return buildcampaign.ErrInvalidCampaign
	}
	matchID := campaign.DeriveOffensiveMatchID(a.CampaignID, a.TeamID)
	if _, err := tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id,max_active_environments)
		VALUES($1,$2,$3,$4) ON CONFLICT(id) DO NOTHING`, matchID, a.CampaignID, a.TeamID, maxActive); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role)
		SELECT $1,$2,$3,$4,'red' WHERE NOT EXISTS
		(SELECT 1 FROM match_seats WHERE match_id=$2 AND role='red')`, matchID+"-red", matchID, a.CampaignID, a.TeamID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
		VALUES($1,$2,$3,$4,$5) ON CONFLICT(assignment_id) DO NOTHING`, matchID, a.CampaignID, a.ID, a.ScenarioRevisionID, ordinal)
	return err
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
	var mode, state string
	var maxActive int
	if err := tx.QueryRow(ctx, `SELECT mode,state,max_active_per_team FROM campaigns WHERE id=$1 FOR UPDATE`, in.CampaignID).Scan(&mode, &state, &maxActive); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	if mode != string(campaign.ModeAdversarial) || state != "committed" && state != "open" {
		return buildcampaign.PairingResult{}, buildcampaign.ErrInvalidCampaign
	}
	var occupied int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM assignments a
		JOIN match_environments e ON e.assignment_id=a.id
		JOIN matches m ON m.id=e.match_id
		WHERE m.campaign_id=$1 AND m.red_team_id=$2 AND a.active`, in.CampaignID, in.RedTeamID).Scan(&occupied); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	matchID := campaign.DeriveAdversarialMatchID(in.CampaignID, in.RedTeamID, in.BlueTeamID)
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM matches WHERE campaign_id=$1 AND red_team_id=$2 AND blue_team_id=$3)`, in.CampaignID, in.RedTeamID, in.BlueTeamID).Scan(&exists); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	if exists {
		return buildcampaign.PairingResult{}, fmt.Errorf("red-blue pairing already exists")
	}
	if _, err := tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id,blue_team_id,max_active_environments)
		VALUES($1,$2,$3,$4,$5)`, matchID, in.CampaignID, in.RedTeamID, in.BlueTeamID, maxActive); err != nil {
		return buildcampaign.PairingResult{}, err
	}
	for _, seat := range []struct{ team, role string }{{in.RedTeamID, "red"}, {in.BlueTeamID, "blue"}} {
		if _, err := tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role)
			VALUES($1,$2,$3,$4,$5)`, matchID+"-"+seat.role, matchID, in.CampaignID, seat.team, seat.role); err != nil {
			return buildcampaign.PairingResult{}, err
		}
	}
	result := buildcampaign.PairingResult{MatchID: matchID, AssignmentIDs: make([]string, 0, len(assignments))}
	seen := make(map[string]bool, len(assignments))
	for _, ac := range assignments {
		a := ac.Assignment
		if a.CampaignID != in.CampaignID || a.TeamID != in.RedTeamID || a.RedTeamID != in.RedTeamID || a.BlueTeamID != in.BlueTeamID || a.ScenarioRevisionID == "" || seen[a.ScenarioRevisionID] {
			return buildcampaign.PairingResult{}, buildcampaign.ErrInvalidCampaign
		}
		seen[a.ScenarioRevisionID] = true
		var ordinal int
		if err := tx.QueryRow(ctx, `SELECT ordinal FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2 AND retired_at IS NULL`, in.CampaignID, a.ScenarioRevisionID).Scan(&ordinal); err != nil {
			return buildcampaign.PairingResult{}, err
		}
		a.Active = false
		flagsJSON, err := marshalFlags(a.CanaryFlags)
		if err != nil {
			return buildcampaign.PairingResult{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,sysbox_revision,canary_variable,topology_name,inputs_digest,ready_deadline_at,active)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,LEAST((SELECT window_close_at FROM campaigns WHERE id=$2),$9),$10)`, a.ID, a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.RuntimeRevision, flagsJSON, a.TopologyName, a.InputsDigest, a.ReadyDeadlineAt, a.Active); err != nil {
			return buildcampaign.PairingResult{}, fmt.Errorf("insert pairing environment: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
			VALUES($1,$2,$3,$4,$5)`, matchID, in.CampaignID, a.ID, a.ScenarioRevisionID, ordinal); err != nil {
			return buildcampaign.PairingResult{}, err
		}
		if err := recordResetGeneration(ctx, tx, a.ID, a.Generation, ""); err != nil {
			return buildcampaign.PairingResult{}, err
		}
		for _, f := range ac.FlagInstances {
			if _, err := tx.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest)
				VALUES($1,$2,$3,$4,$5)`, a.ID, f.Generation, f.ObjectiveKey, f.DerivationVersion, f.Digest); err != nil {
				return buildcampaign.PairingResult{}, err
			}
		}
		if err := appendAssignmentEvent(ctx, tx, reconcile.Event{AssignmentID: a.ID, OccurredAt: time.Now(), Actor: "gateway", FromPhase: "none", ToPhase: "queued", Reason: "paired"}); err != nil {
			return buildcampaign.PairingResult{}, err
		}
		result.AssignmentIDs = append(result.AssignmentIDs, a.ID)
	}
	if err := validateReleaseMembership(ctx, tx, in.CampaignID); err != nil {
		return result, err
	}
	decisions, err := readReleases(ctx, tx, result.AssignmentIDs)
	if err != nil {
		return result, err
	}
	for _, id := range result.AssignmentIDs {
		if decisions[id].Available && occupied < maxActive {
			if _, err = tx.Exec(ctx, `UPDATE assignments SET active=true WHERE id=$1`, id); err != nil {
				return result, err
			}
			occupied++
		}
	}
	return result, tx.Commit(ctx)
}
