package sandbox

import (
	"errors"
	"net/netip"
	"time"
)

var (
	ErrInvalidNetworkLease = errors.New("invalid network lease")
	ErrNetworkCapacity     = errors.New("network capacity exhausted")
)

type NetworkLeaseState string

const (
	NetworkLeaseActive   NetworkLeaseState = "active"
	NetworkLeaseCooling  NetworkLeaseState = "cooling"
	NetworkLeaseReusable NetworkLeaseState = "reusable"
)

type NetworkLease struct {
	snapshot NetworkLeaseSnapshot
}

type NetworkLeaseSnapshot struct {
	SandboxID    string
	Generation   int64
	Provider     string
	AddressSpace netip.Prefix
	SubnetCIDR   netip.Prefix
	State        NetworkLeaseState
	CreatedAt    time.Time
	ReleasedAt   *time.Time
	ReusableAt   *time.Time
}

func RehydrateNetworkLease(snapshot NetworkLeaseSnapshot) (NetworkLease, error) {
	if err := validateNetworkLeaseSnapshot(snapshot); err != nil {
		return NetworkLease{}, err
	}
	return NetworkLease{snapshot: cloneNetworkLeaseSnapshot(snapshot)}, nil
}

func (l NetworkLease) Snapshot() NetworkLeaseSnapshot {
	return cloneNetworkLeaseSnapshot(l.snapshot)
}

func validateNetworkLeaseSnapshot(snapshot NetworkLeaseSnapshot) error {
	if snapshot.SandboxID == "" || snapshot.Generation < 1 || snapshot.Provider == "" || snapshot.CreatedAt.IsZero() {
		return ErrInvalidNetworkLease
	}
	if !validNetworkPrefix(snapshot.AddressSpace) || !validNetworkPrefix(snapshot.SubnetCIDR) || snapshot.SubnetCIDR.Bits() != 24 {
		return ErrInvalidNetworkLease
	}
	if snapshot.AddressSpace.Bits() > snapshot.SubnetCIDR.Bits() || !snapshot.AddressSpace.Contains(snapshot.SubnetCIDR.Addr()) {
		return ErrInvalidNetworkLease
	}
	switch snapshot.State {
	case NetworkLeaseActive:
		if snapshot.ReleasedAt != nil || snapshot.ReusableAt != nil {
			return ErrInvalidNetworkLease
		}
	case NetworkLeaseCooling, NetworkLeaseReusable:
		if snapshot.ReleasedAt == nil || snapshot.ReusableAt == nil || snapshot.ReleasedAt.Before(snapshot.CreatedAt) || !snapshot.ReusableAt.After(*snapshot.ReleasedAt) {
			return ErrInvalidNetworkLease
		}
	default:
		return ErrInvalidNetworkLease
	}
	return nil
}

func validNetworkPrefix(prefix netip.Prefix) bool {
	return prefix.IsValid() && prefix.Addr().Is4() && prefix == prefix.Masked()
}

func cloneNetworkLeaseSnapshot(snapshot NetworkLeaseSnapshot) NetworkLeaseSnapshot {
	snapshot.ReleasedAt = cloneTime(snapshot.ReleasedAt)
	snapshot.ReusableAt = cloneTime(snapshot.ReusableAt)
	return snapshot
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
