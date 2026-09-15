package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func (r *CampaignRepository) ListCampaigns(ctx context.Context) ([]CampaignRow, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, name, state, disclosure, window_open_at, window_close_at
		FROM campaigns
		ORDER BY id
	`)
	if err != nil {
		return nil, fmt.Errorf("postgres: list campaigns: %w", err)
	}
	defer rows.Close()

	var out []CampaignRow
	for rows.Next() {
		var (
			c     CampaignRow
			state string
		)
		if err := rows.Scan(&c.ID, &c.Name, &state, &c.Disclosure, &c.WindowOpenAt, &c.WindowCloseAt); err != nil {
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

func (r *CampaignRepository) GetCampaignDetail(ctx context.Context, campaignID string) (CampaignDetailRow, error) {
	c, _, err := r.GetCampaign(ctx, campaignID)
	if errors.Is(err, campaign.ErrNotFound) {
		return CampaignDetailRow{}, ErrNotFound
	}
	if err != nil {
		return CampaignDetailRow{}, err
	}

	detail := CampaignDetailRow{Campaign: c}

	teamRows, err := r.pool.Query(ctx, `
		SELECT team_id, name
		FROM campaign_teams
		WHERE campaign_id = $1
		ORDER BY team_id
	`, campaignID)
	if err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: list teams for campaign %s: %w", campaignID, err)
	}
	defer teamRows.Close()
	for teamRows.Next() {
		var t CampaignTeamRow
		if err := teamRows.Scan(&t.ID, &t.Name); err != nil {
			return CampaignDetailRow{}, fmt.Errorf("postgres: scan campaign team: %w", err)
		}
		detail.Teams = append(detail.Teams, t)
	}
	if err := teamRows.Err(); err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: iterate campaign teams: %w", err)
	}

	scenarioRows, err := r.pool.Query(ctx, `
		SELECT revision_id, display_name, ordinal
		FROM campaign_scenarios
		WHERE campaign_id = $1
		ORDER BY ordinal
	`, campaignID)
	if err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: list scenarios for campaign %s: %w", campaignID, err)
	}
	defer scenarioRows.Close()
	for scenarioRows.Next() {
		var sc CampaignScenarioRow
		if err := scenarioRows.Scan(&sc.RevisionID, &sc.DisplayName, &sc.Ordinal); err != nil {
			return CampaignDetailRow{}, fmt.Errorf("postgres: scan campaign scenario: %w", err)
		}
		detail.Scenarios = append(detail.Scenarios, sc)
	}
	if err := scenarioRows.Err(); err != nil {
		return CampaignDetailRow{}, fmt.Errorf("postgres: iterate campaign scenarios: %w", err)
	}

	return detail, nil
}
