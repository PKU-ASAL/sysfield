package postgres

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) GetNetworkLease(ctx context.Context, sandboxID string, generation int64) (sandbox.NetworkLease, error) {
	row := s.pool.QueryRow(ctx, `SELECT sandbox_id,generation,provider,address_space::text,subnet_cidr::text,state,created_at,released_at,reusable_at
		FROM network_leases WHERE sandbox_id=$1 AND generation=$2`, sandboxID, generation)
	return scanNetworkLease(row)
}

func (s *Store) ResolveActiveNetworkLeaseGeneration(ctx context.Context, sandboxID string) (int64, error) {
	var generation int64
	err := s.pool.QueryRow(ctx, `SELECT min(generation) FROM network_leases WHERE sandbox_id=$1 AND state='active' HAVING count(*)=1`, sandboxID).Scan(&generation)
	return generation, mapError(err)
}

func (s *Store) ReleaseNetworkLease(ctx context.Context, sandboxID string, generation int64, releasedAt time.Time, cooldown time.Duration) (sandbox.NetworkLease, error) {
	if sandboxID == "" || generation < 1 || releasedAt.IsZero() || cooldown <= 0 {
		return sandbox.NetworkLease{}, sandbox.ErrConflict
	}
	row := s.pool.QueryRow(ctx, `UPDATE network_leases
		SET state='cooling', released_at=$3::timestamptz, reusable_at=$3::timestamptz+$4::interval
		WHERE sandbox_id=$1 AND generation=$2 AND state='active'
		RETURNING sandbox_id,generation,provider,address_space::text,subnet_cidr::text,state,created_at,released_at,reusable_at`,
		sandboxID, generation, releasedAt, cooldown.String())
	lease, err := scanNetworkLease(row)
	if err == nil {
		return lease, nil
	}
	if !errors.Is(err, sandbox.ErrNotFound) {
		return sandbox.NetworkLease{}, err
	}
	return s.GetNetworkLease(ctx, sandboxID, generation)
}

type networkLeaseRow interface {
	Scan(...any) error
}

func scanNetworkLease(row networkLeaseRow) (sandbox.NetworkLease, error) {
	var snapshot sandbox.NetworkLeaseSnapshot
	var addressSpace, subnetCIDR string
	if err := row.Scan(&snapshot.SandboxID, &snapshot.Generation, &snapshot.Provider, &addressSpace, &subnetCIDR,
		&snapshot.State, &snapshot.CreatedAt, &snapshot.ReleasedAt, &snapshot.ReusableAt); err != nil {
		return sandbox.NetworkLease{}, mapError(err)
	}
	snapshot.CreatedAt = snapshot.CreatedAt.UTC()
	snapshot.ReleasedAt = utcTime(snapshot.ReleasedAt)
	snapshot.ReusableAt = utcTime(snapshot.ReusableAt)
	var err error
	snapshot.AddressSpace, err = netip.ParsePrefix(addressSpace)
	if err != nil {
		return sandbox.NetworkLease{}, sandbox.ErrInvalidNetworkLease
	}
	snapshot.SubnetCIDR, err = netip.ParsePrefix(subnetCIDR)
	if err != nil {
		return sandbox.NetworkLease{}, sandbox.ErrInvalidNetworkLease
	}
	return sandbox.RehydrateNetworkLease(snapshot)
}

func utcTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	utc := value.UTC()
	return &utc
}
