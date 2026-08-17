package postgres

import (
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFirstFreeSubnetSkipsReservedRunnerPool(t *testing.T) {
	config := NetworkConfig{
		AddressSpace: netip.MustParsePrefix("10.250.0.0/23"),
		SubnetBits:   24,
		Cooldown:     time.Minute,
		ReservedCIDRs: []netip.Prefix{
			netip.MustParsePrefix("10.250.0.0/24"),
		},
	}

	got, ok := firstFreeSubnet(config, nil)
	require.True(t, ok)
	require.Equal(t, netip.MustParsePrefix("10.250.1.0/24"), got)
}

func TestFirstFreeSubnetReportsCapacityWhenEverySubnetIsReserved(t *testing.T) {
	config := NetworkConfig{
		AddressSpace: netip.MustParsePrefix("10.250.0.0/23"),
		SubnetBits:   24,
		Cooldown:     time.Minute,
		ReservedCIDRs: []netip.Prefix{
			netip.MustParsePrefix("10.250.0.0/24"),
			netip.MustParsePrefix("10.250.1.0/24"),
		},
	}

	_, ok := firstFreeSubnet(config, nil)
	require.False(t, ok)
}
