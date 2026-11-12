package postgres

import (
	"context"
	"fmt"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

// LeaseByPeer retains the original gateway even after revocation. Looking up
// today's placement would direct an old peer's deletion to the wrong worker.
func (s *AccessStore) LeaseByPeer(ctx context.Context, peerID string) (coreaccess.AccessLease, error) {
	var lease coreaccess.AccessLease
	err := s.pool.QueryRow(ctx, `SELECT assignment_id,peer_id,
		COALESCE(topology,''),COALESCE(agent_id,''),COALESCE(gateway_id,''),
		COALESCE(gateway_url,''),COALESCE(gateway_endpoint,''),COALESCE(generation,0)
		FROM access_leases WHERE peer_id=$1 ORDER BY granted_at DESC LIMIT 1`, peerID).
		Scan(&lease.AssignmentID, &lease.PeerID, &lease.Topology, &lease.AgentID,
			&lease.GatewayID, &lease.GatewayURL, &lease.GatewayEndpoint, &lease.Generation)
	return lease, err
}

// SavePlacement persists the placement used to route access. A topology name
// is generation-specific, so a later observation may refresh timestamps and
// routing metadata but cannot silently change its generation.
func (s *AccessStore) SavePlacement(ctx context.Context, p coreaccess.TopologyPlacement) error {
	result, err := s.pool.Exec(ctx, `
		INSERT INTO topology_placements
			(topology, agent_id, protocol, gateway_id, gateway_url, generation, bound_at, observed_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (topology) DO UPDATE SET
			agent_id=EXCLUDED.agent_id, protocol=EXCLUDED.protocol,
			gateway_id=EXCLUDED.gateway_id, gateway_url=EXCLUDED.gateway_url,
			bound_at=EXCLUDED.bound_at, observed_at=EXCLUDED.observed_at
		WHERE topology_placements.generation=EXCLUDED.generation
	`, p.Topology, p.AgentID, p.Protocol, p.GatewayID, p.GatewayURL, p.Generation, p.BoundAt, p.ObservedAt)
	if err != nil {
		return fmt.Errorf("postgres: save topology placement %s: %w", p.Topology, err)
	}
	if result.RowsAffected() == 0 {
		return fmt.Errorf("postgres: topology placement %s generation conflict", p.Topology)
	}
	return nil
}
