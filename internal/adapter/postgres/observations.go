package postgres

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/pku-asal/cyberfield/internal/app/query"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func (s *AssignmentRepository) RegisterObservation(ctx context.Context, topology string) (string, error) {
	split := strings.LastIndex(topology, "-g")
	if split < 0 || len(topology) > 200 || strings.ContainsAny(topology, "/\\") {
		return "", fmt.Errorf("invalid topology")
	}
	generation, err := strconv.Atoi(topology[split+2:])
	if err != nil || generation < 0 || strconv.Itoa(generation) != topology[split+2:] {
		return "", fmt.Errorf("invalid generation")
	}
	// Prefix is a candidate lookup, never a campaign/team attribution. Verify
	// by deriving the complete name from trusted DB fields, including old generations.
	rows, err := s.pool.Query(ctx, `SELECT id,campaign_id,team_id,revision_id FROM assignments
 WHERE regexp_replace(topology_name,'-g[0-9]+$','')=$1 AND generation >= $2`, topology[:split], generation)
	if err != nil {
		return "", err
	}
	var matches []string
	for rows.Next() {
		var id, cid, tid, revision string
		if err = rows.Scan(&id, &cid, &tid, &revision); err != nil {
			rows.Close()
			return "", err
		}
		derived, e := campaign.DeriveTopologyName(cid, tid, revision, generation)
		if e == nil && derived == topology {
			matches = append(matches, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", query.ErrNotFound
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO observations(assignment_id,source,external_ref,occurred_at,metadata)
 VALUES($1,'tetragon-jsonl',$2,now(),jsonb_build_object('topology',$3::text,'generation',$4::int,'format','jsonl-directory'))
 ON CONFLICT(assignment_id,source,external_ref) WHERE source='tetragon-jsonl' DO NOTHING`,
		matches[0], "campaigns/observations/"+topology, topology, generation)
	if err != nil {
		return "", err
	}
	var campaignID, teamID string
	if err := s.pool.QueryRow(ctx, `SELECT campaign_id,team_id FROM assignments WHERE id=$1`, matches[0]).Scan(&campaignID, &teamID); err != nil {
		return "", err
	}
	var tenant string
	err = s.pool.QueryRow(ctx, `SELECT match_group_id FROM match_group_environments WHERE assignment_id=$1`, matches[0]).Scan(&tenant)
	if err == nil {
		return tenant, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	return campaign.DeriveMatchGroupID(campaignID, teamID), nil
}
