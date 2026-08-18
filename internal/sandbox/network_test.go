package sandbox

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNetworkLeaseRehydratesValidStates(t *testing.T) {
	now := time.Date(2026, 8, 15, 10, 0, 0, 0, time.UTC)
	addressSpace := netip.MustParsePrefix("10.0.0.0/8")
	subnet := netip.MustParsePrefix("10.23.41.0/24")

	active, err := RehydrateNetworkLease(NetworkLeaseSnapshot{
		SandboxID: "box-1", Generation: 1, Provider: "sysbox",
		AddressSpace: addressSpace, SubnetCIDR: subnet,
		State: NetworkLeaseActive, CreatedAt: now,
	})
	require.NoError(t, err)
	require.Equal(t, NetworkLeaseSnapshot{
		SandboxID: "box-1", Generation: 1, Provider: "sysbox",
		AddressSpace: addressSpace, SubnetCIDR: subnet,
		State: NetworkLeaseActive, CreatedAt: now,
	}, active.Snapshot())

	releasedAt := now.Add(time.Hour)
	reusableAt := releasedAt.Add(10 * time.Minute)
	cooling, err := RehydrateNetworkLease(NetworkLeaseSnapshot{
		SandboxID: "box-2", Generation: 2, Provider: "sysbox",
		AddressSpace: addressSpace, SubnetCIDR: netip.MustParsePrefix("10.23.42.0/24"),
		State: NetworkLeaseCooling, CreatedAt: now,
		ReleasedAt: &releasedAt, ReusableAt: &reusableAt,
	})
	require.NoError(t, err)
	require.Equal(t, reusableAt, *cooling.Snapshot().ReusableAt)

	reusable, err := RehydrateNetworkLease(NetworkLeaseSnapshot{
		SandboxID: "box-3", Generation: 1, Provider: "sysbox",
		AddressSpace: addressSpace, SubnetCIDR: netip.MustParsePrefix("10.23.43.0/24"),
		State: NetworkLeaseReusable, CreatedAt: now,
		ReleasedAt: &releasedAt, ReusableAt: &reusableAt,
	})
	require.NoError(t, err)
	require.Equal(t, NetworkLeaseReusable, reusable.Snapshot().State)
}

func TestNetworkLeaseRejectsInvalidCIDRs(t *testing.T) {
	now := time.Now().UTC()
	tests := []NetworkLeaseSnapshot{
		{SandboxID: "box", Generation: 1, Provider: "sysbox", AddressSpace: netip.Prefix{}, SubnetCIDR: netip.MustParsePrefix("10.0.1.0/24"), State: NetworkLeaseActive, CreatedAt: now},
		{SandboxID: "box", Generation: 1, Provider: "sysbox", AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.0.0.0/25"), State: NetworkLeaseActive, CreatedAt: now},
		{SandboxID: "box", Generation: 1, Provider: "sysbox", AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("11.0.0.0/24"), State: NetworkLeaseActive, CreatedAt: now},
		{SandboxID: "box", Generation: 1, Provider: "sysbox", AddressSpace: netip.MustParsePrefix("2001:db8::/32"), SubnetCIDR: netip.MustParsePrefix("2001:db8::/24"), State: NetworkLeaseActive, CreatedAt: now},
	}
	for _, snapshot := range tests {
		_, err := RehydrateNetworkLease(snapshot)
		require.ErrorIs(t, err, ErrInvalidNetworkLease)
	}
}

func TestNetworkLeaseRejectsInvalidLifecycleTimestamps(t *testing.T) {
	now := time.Now().UTC()
	releasedAt := now.Add(time.Minute)
	reusableAt := releasedAt.Add(10 * time.Minute)
	valid := NetworkLeaseSnapshot{
		SandboxID: "box", Generation: 1, Provider: "sysbox",
		AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.0.1.0/24"),
		State: NetworkLeaseActive, CreatedAt: now,
	}

	activeWithRelease := valid
	activeWithRelease.ReleasedAt, activeWithRelease.ReusableAt = &releasedAt, &reusableAt
	_, err := RehydrateNetworkLease(activeWithRelease)
	require.ErrorIs(t, err, ErrInvalidNetworkLease)

	coolingWithoutTimes := valid
	coolingWithoutTimes.State = NetworkLeaseCooling
	_, err = RehydrateNetworkLease(coolingWithoutTimes)
	require.ErrorIs(t, err, ErrInvalidNetworkLease)

	invalidOrder := coolingWithoutTimes
	invalidOrder.ReleasedAt, invalidOrder.ReusableAt = &releasedAt, &releasedAt
	_, err = RehydrateNetworkLease(invalidOrder)
	require.ErrorIs(t, err, ErrInvalidNetworkLease)

	releasedBeforeCreation := coolingWithoutTimes
	before := now.Add(-time.Second)
	releasedBeforeCreation.ReleasedAt, releasedBeforeCreation.ReusableAt = &before, &reusableAt
	_, err = RehydrateNetworkLease(releasedBeforeCreation)
	require.ErrorIs(t, err, ErrInvalidNetworkLease)
}
