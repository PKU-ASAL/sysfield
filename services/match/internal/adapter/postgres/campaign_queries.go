package postgres

import (
	"context"
	"errors"
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func (r *CampaignRepository) ListCampaigns(ctx context.Context) ([]campaignquery.Summary, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT c.id, c.name, c.state, c.mode, c.disclosure, c.window_open_at, c.window_close_at,
		       CASE WHEN c.state <> 'archived' THEN 'not_applicable'
		            WHEN NOT EXISTS (SELECT 1 FROM assignments a
		                             LEFT JOIN assignment_cleanup ac ON ac.assignment_id = a.id
		                             WHERE a.campaign_id = c.id AND COALESCE(ac.state, 'pending') <> 'complete')
		            THEN 'complete' ELSE 'pending' END
		FROM campaigns c
		ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list campaigns: %w", err)
	}
	defer rows.Close()

	var out []campaignquery.Summary
	for rows.Next() {
		var (
			c     campaignquery.Summary
			state string
		)
		if err := rows.Scan(&c.ID, &c.Name, &state, &c.Mode, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt, &c.CleanupState); err != nil {
			return nil, fmt.Errorf("postgres: scan campaign: %w", err)
		}
		c.State = campaign.State(state)
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: iterate campaigns: %w", err)
	}
	return out, nil
}

func (r *CampaignRepository) GetCampaignDetail(ctx context.Context, campaignID string) (campaignquery.Detail, error) {
	c, _, err := r.GetCampaign(ctx, campaignID)
	if errors.Is(err, campaign.ErrNotFound) {
		return campaignquery.Detail{}, query.ErrNotFound
	}
	if err != nil {
		return campaignquery.Detail{}, err
	}

	detail := campaignquery.Detail{Campaign: c}

	teamRows, err := r.pool.Query(ctx, `
		SELECT t.team_id,t.name,t.contact_email,COALESCE(t.member_user_id::text,''),u.activated_at IS NOT NULL
		FROM campaign_teams t LEFT JOIN users u ON u.id=t.member_user_id
		WHERE campaign_id = $1
		ORDER BY team_id
	`, campaignID)
	if err != nil {
		return campaignquery.Detail{}, fmt.Errorf("postgres: list teams for campaign %s: %w", campaignID, err)
	}
	defer teamRows.Close()
	for teamRows.Next() {
		var t campaignquery.Team
		if err := teamRows.Scan(&t.ID, &t.Name, &t.Email, &t.UserID, &t.Activated); err != nil {
			return campaignquery.Detail{}, fmt.Errorf("postgres: scan campaign team: %w", err)
		}
		detail.Teams = append(detail.Teams, t)
	}
	if err := teamRows.Err(); err != nil {
		return campaignquery.Detail{}, fmt.Errorf("postgres: iterate campaign teams: %w", err)
	}

	scenarioRows, err := r.pool.Query(ctx, `
		SELECT revision_id, display_name, ordinal, retired_at IS NOT NULL, cs.release_mode,
 ARRAY(SELECT prerequisite_revision_id FROM campaign_scenario_dependencies d WHERE d.campaign_id=cs.campaign_id AND d.revision_id=cs.revision_id ORDER BY prerequisite_revision_id), CASE WHEN EXISTS(SELECT 1 FROM assignments a LEFT JOIN assignment_cleanup ac ON ac.assignment_id=a.id WHERE a.campaign_id=cs.campaign_id AND a.revision_id=cs.revision_id AND a.retired_at IS NOT NULL AND COALESCE(ac.state,'pending')<>'complete') THEN 'pending' ELSE 'complete' END
		FROM campaign_scenarios cs
		WHERE campaign_id = $1
		ORDER BY ordinal
	`, campaignID)
	if err != nil {
		return campaignquery.Detail{}, fmt.Errorf("postgres: list scenarios for campaign %s: %w", campaignID, err)
	}
	defer scenarioRows.Close()
	for scenarioRows.Next() {
		var sc campaignquery.Scenario
		if err := scenarioRows.Scan(&sc.RevisionID, &sc.DisplayName, &sc.Ordinal, &sc.Retired, &sc.Release.Mode, &sc.Release.Prerequisites, &sc.CleanupState); err != nil {
			return campaignquery.Detail{}, fmt.Errorf("postgres: scan campaign scenario: %w", err)
		}
		if sc.Retired {
			detail.RetiredScenarios = append(detail.RetiredScenarios, sc)
		} else {
			detail.Scenarios = append(detail.Scenarios, sc)
		}
	}
	if err := scenarioRows.Err(); err != nil {
		return campaignquery.Detail{}, fmt.Errorf("postgres: iterate campaign scenarios: %w", err)
	}

	return detail, nil
}
