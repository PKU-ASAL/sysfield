package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

func (s *Store) PreflightNetworkCapacity(ctx context.Context, runnerPool netip.Prefix) (competition.NetworkPreflight, error) {
	if s == nil || !runnerPool.IsValid() || !runnerPool.Addr().Is4() || runnerPool != runnerPool.Masked() {
		return competition.NetworkPreflight{}, fmt.Errorf("invalid preflight network configuration")
	}
	totalCIDRs := 0
	config := s.networkConfig
	base := config.AddressSpace.Addr().As4()
	baseValue := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	count := uint32(1) << uint(config.SubnetBits-config.AddressSpace.Bits())
	step := uint32(1) << uint(32-config.SubnetBits)
	for index := uint32(0); index < count; index++ {
		value := baseValue + index*step
		prefix := netip.PrefixFrom(netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)}), config.SubnetBits)
		reserved := false
		for _, carveOut := range config.ReservedCIDRs {
			if prefix.Overlaps(carveOut) {
				reserved = true
				break
			}
		}
		if !reserved {
			totalCIDRs++
		}
	}
	var usedCIDRs, usedRunner int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM network_leases WHERE provider='sysbox' AND address_space=$1 AND state IN ('active','cooling')`, config.AddressSpace.String()).Scan(&usedCIDRs); err != nil {
		return competition.NetworkPreflight{}, fmt.Errorf("count active network leases: %w", err)
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(DISTINCT client_address) FROM access_leases WHERE state IN ('requested','configuring','active','revoking') AND client_address <<= $1::cidr`, runnerPool.String()).Scan(&usedRunner); err != nil {
		return competition.NetworkPreflight{}, fmt.Errorf("count active runner addresses: %w", err)
	}
	runnerTotal := (1 << uint(32-runnerPool.Bits())) - 3
	reservedConfigured := false
	for _, reserved := range config.ReservedCIDRs {
		if reserved.Contains(runnerPool.Addr()) && reserved.Contains(lastAddress(runnerPool)) {
			reservedConfigured = true
			break
		}
	}
	return competition.NetworkPreflight{SandboxCIDRs: max(0, totalCIDRs-usedCIDRs), RunnerClientAddrs: max(0, runnerTotal-usedRunner), ReservedConfigured: reservedConfigured}, nil
}

func lastAddress(prefix netip.Prefix) netip.Addr {
	bytes := prefix.Addr().As4()
	value := uint32(bytes[0])<<24 | uint32(bytes[1])<<16 | uint32(bytes[2])<<8 | uint32(bytes[3])
	value += uint32((uint64(1) << uint(32-prefix.Bits())) - 1)
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
}

var legacySandboxOrdinal = regexp.MustCompile(`-(\d{3})$`)

func validateNetworkConfig(config NetworkConfig) error {
	if !config.AddressSpace.IsValid() || !config.AddressSpace.Addr().Is4() || config.AddressSpace != config.AddressSpace.Masked() {
		return fmt.Errorf("network address space must be a masked IPv4 prefix")
	}
	if config.SubnetBits != 24 || config.SubnetBits <= config.AddressSpace.Bits() {
		return fmt.Errorf("network subnet bits must be 24 and more specific than address space")
	}
	if config.Cooldown <= 0 {
		return fmt.Errorf("network lease cooldown must be positive")
	}
	for _, reserved := range config.ReservedCIDRs {
		if !reserved.IsValid() || !reserved.Addr().Is4() || reserved != reserved.Masked() {
			return fmt.Errorf("reserved network must be a masked IPv4 prefix")
		}
	}
	return nil
}

func (s *Store) allocateNetworkLease(ctx context.Context, tx pgx.Tx, box sandbox.Sandbox) (sandbox.NetworkLease, error) {
	config := s.networkConfig
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, box.Provider(), config.AddressSpace.String()); err != nil {
		return sandbox.NetworkLease{}, fmt.Errorf("lock network address space: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE network_leases SET state='reusable' WHERE provider=$1 AND address_space=$2 AND state='cooling' AND reusable_at <= now()`, box.Provider(), config.AddressSpace.String()); err != nil {
		return sandbox.NetworkLease{}, fmt.Errorf("release cooled network leases: %w", err)
	}
	rows, err := tx.Query(ctx, `SELECT subnet_cidr::text FROM network_leases WHERE provider=$1 AND address_space=$2 AND state IN ('active','cooling')`, box.Provider(), config.AddressSpace.String())
	if err != nil {
		return sandbox.NetworkLease{}, fmt.Errorf("list allocated networks: %w", err)
	}
	used := make(map[netip.Prefix]struct{})
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return sandbox.NetworkLease{}, fmt.Errorf("scan allocated network: %w", err)
		}
		prefix, err := netip.ParsePrefix(raw)
		if err != nil {
			rows.Close()
			return sandbox.NetworkLease{}, fmt.Errorf("parse allocated network: %w", err)
		}
		used[prefix] = struct{}{}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return sandbox.NetworkLease{}, fmt.Errorf("list allocated networks: %w", err)
	}
	subnet, ok := firstFreeSubnet(config, used)
	if !ok {
		return sandbox.NetworkLease{}, sandbox.ErrNetworkCapacity
	}
	createdAt := box.CreatedAt().UTC()
	row := tx.QueryRow(ctx, `INSERT INTO network_leases
		(sandbox_id,generation,provider,address_space,subnet_cidr,state,created_at)
		VALUES($1,$2,$3,$4,$5,'active',$6)
		RETURNING sandbox_id,generation,provider,address_space::text,subnet_cidr::text,state,created_at,released_at,reusable_at`,
		box.ID(), box.Generation(), box.Provider(), config.AddressSpace.String(), subnet.String(), createdAt)
	lease, err := scanNetworkLease(row)
	if errors.Is(err, sandbox.ErrAlreadyExists) {
		return sandbox.NetworkLease{}, sandbox.ErrNetworkCapacity
	}
	return lease, err
}

func firstFreeSubnet(config NetworkConfig, used map[netip.Prefix]struct{}) (netip.Prefix, bool) {
	base := config.AddressSpace.Addr().As4()
	baseValue := uint32(base[0])<<24 | uint32(base[1])<<16 | uint32(base[2])<<8 | uint32(base[3])
	count := uint32(1) << uint(config.SubnetBits-config.AddressSpace.Bits())
	step := uint32(1) << uint(32-config.SubnetBits)
	for index := uint32(0); index < count; index++ {
		value := baseValue + index*step
		addr := netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
		prefix := netip.PrefixFrom(addr, config.SubnetBits)
		reserved := false
		for _, carveOut := range config.ReservedCIDRs {
			if prefix.Overlaps(carveOut) {
				reserved = true
				break
			}
		}
		if reserved {
			continue
		}
		if _, exists := used[prefix]; !exists {
			return prefix, true
		}
	}
	return netip.Prefix{}, false
}

// RegisterLegacyNetworkLeases records the exact CIDRs used by the former
// SHA-256 plus sandbox ordinal renderer. It never selects a replacement CIDR.
func (s *Store) RegisterLegacyNetworkLeases(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin legacy network registration: %w", err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS network_lease_backfills (
		name text PRIMARY KEY,
		completed_at timestamptz NOT NULL
	)`); err != nil {
		return fmt.Errorf("create legacy network marker: %w", err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('cyberfield:legacy-network-registration', 0))`); err != nil {
		return fmt.Errorf("lock legacy network registration: %w", err)
	}
	var claimed bool
	if err := tx.QueryRow(ctx, `INSERT INTO network_lease_backfills (name,completed_at)
		VALUES ('sha256-ordinal-v1', now()) ON CONFLICT (name) DO NOTHING RETURNING true`).Scan(&claimed); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("claim legacy network registration: %w", err)
	}
	if !claimed {
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit legacy network marker check: %w", err)
		}
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT s.id,s.generation,s.provider,s.created_at
		FROM sandboxes s LEFT JOIN network_leases n ON n.sandbox_id=s.id AND n.generation=s.generation
		WHERE n.sandbox_id IS NULL ORDER BY s.id`)
	if err != nil {
		return fmt.Errorf("list legacy sandboxes: %w", err)
	}
	type legacySandbox struct {
		id, provider string
		generation   int64
		createdAt    time.Time
	}
	var missing []legacySandbox
	for rows.Next() {
		var item legacySandbox
		if err := rows.Scan(&item.id, &item.generation, &item.provider, &item.createdAt); err != nil {
			rows.Close()
			return fmt.Errorf("scan legacy sandbox: %w", err)
		}
		missing = append(missing, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list legacy sandboxes: %w", err)
	}
	legacySpace := netip.MustParsePrefix("10.0.0.0/8")
	for _, item := range missing {
		subnet, err := legacySubnet(item.id)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO network_leases
			(sandbox_id,generation,provider,address_space,subnet_cidr,state,created_at)
			VALUES($1,$2,$3,$4,$5,'active',$6)`, item.id, item.generation, item.provider, legacySpace.String(), subnet.String(), item.createdAt.UTC())
		if err != nil {
			return fmt.Errorf("register legacy network for sandbox %q: %w", item.id, mapError(err))
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit legacy network registration: %w", err)
	}
	return nil
}

func legacySubnet(sandboxID string) (netip.Prefix, error) {
	match := legacySandboxOrdinal.FindStringSubmatch(sandboxID)
	if len(match) != 2 {
		return netip.Prefix{}, fmt.Errorf("legacy sandbox %q has no three-digit ordinal", sandboxID)
	}
	ordinal, err := strconv.Atoi(match[1])
	if err != nil || ordinal < 1 || ordinal > 254 {
		return netip.Prefix{}, fmt.Errorf("legacy sandbox %q ordinal must be between 1 and 254", sandboxID)
	}
	identity := sandboxID[:len(sandboxID)-len(match[0])]
	digest := sha256.Sum256([]byte(identity))
	base := uint32(digest[0])<<8 | uint32(digest[1])
	index := (base + uint32(ordinal)) & 0xffff
	return netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(index >> 8), byte(index), 0}), 24), nil
}
