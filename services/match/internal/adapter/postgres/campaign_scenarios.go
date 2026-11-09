package postgres

import (
	"context"
	"errors"
	"slices"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
)

func (s *CampaignRepository) ReplaceScenarios(ctx context.Context, campaignID string, expected []string, scenarios []buildcampaign.ScenarioSnapshot) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state string
	if err = tx.QueryRow(ctx, `SELECT state FROM campaigns WHERE id=$1 FOR UPDATE`, campaignID).Scan(&state); errors.Is(err, pgx.ErrNoRows) {
		return campaign.ErrNotFound
	} else if err != nil {
		return err
	}
	var occupied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1) OR EXISTS(SELECT 1 FROM matches WHERE campaign_id=$1) OR EXISTS(SELECT 1 FROM assignments WHERE campaign_id=$1)`, campaignID).Scan(&occupied); err != nil {
		return err
	}
	if state != "committed" || occupied {
		return buildcampaign.ErrScenariosFrozen
	}
	current, err := queryRevisionIDs(ctx, tx, `SELECT revision_id FROM campaign_scenarios WHERE campaign_id=ANY($1) ORDER BY ordinal`, []string{campaignID})
	if err != nil {
		return err
	}
	if !slices.Equal(current, expected) {
		return buildcampaign.ErrScenariosFrozen
	}
	if len(scenarios) == 0 {
		return buildcampaign.ErrInvalidCampaign
	}
	ids := make([]string, 0, len(scenarios))
	for _, sc := range scenarios {
		ids = append(ids, sc.RevisionID)
	}
	found, err := queryRevisionIDs(ctx, tx, `SELECT revision_id FROM scenarios WHERE revision_id=ANY($1) ORDER BY revision_id FOR KEY SHARE`, ids)
	if err != nil {
		return err
	}
	if len(found) != len(ids) {
		return buildcampaign.ErrScenarioNotFound
	}
	oldRules, err := loadReleaseRules(ctx, tx, campaignID)
	if err != nil {
		return err
	}
	// Preserve the caller's immutable snapshot when inheriting omitted rules.
	scenarios = slices.Clone(scenarios)
	for i := range scenarios {
		if scenarios[i].Release == nil {
			for _, old := range oldRules {
				if old.RevisionID == scenarios[i].RevisionID {
					rule := old.Rule
					scenarios[i].Release = &rule
					break
				}
			}
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM campaign_scenario_dependencies WHERE campaign_id=$1`, campaignID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM campaign_scenarios WHERE campaign_id=$1`, campaignID); err != nil {
		return err
	}
	for i, sc := range scenarios {
		if _, err = tx.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,$3,$4)`, campaignID, sc.RevisionID, sc.DisplayName, i); err != nil {
			return err
		}
	}
	for _, sc := range scenarios {
		if sc.Release != nil {
			if err = saveReleaseRule(ctx, tx, campaignID, sc.RevisionID, *sc.Release); err != nil {
				return err
			}
		}
	}
	if err = validateReleaseGraph(ctx, tx, campaignID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE campaigns SET version=version+1 WHERE id=$1`, campaignID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
