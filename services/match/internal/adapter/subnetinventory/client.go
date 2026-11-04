// Package subnetinventory reads the existing single-host resource exporter's
// Docker IPAM inventory before a new generation claims its address-space slot.
package subnetinventory

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"io"
	"net/http"
	"net/netip"
	"time"
)

func ExcludedIndexes(ctx context.Context) ([]int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://resource-exporter:39892/network-subnets", nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Docker network inventory unavailable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Docker network inventory status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil || len(raw) > 4<<20 {
		return nil, fmt.Errorf("Docker network inventory response incomplete or too large")
	}
	var subnets []string
	if err := json.Unmarshal(raw, &subnets); err != nil || subnets == nil {
		return nil, fmt.Errorf("invalid Docker network inventory response")
	}
	return excludedIndexes(subnets)
}

func excludedIndexes(subnets []string) ([]int, error) {
	prefixes := make([]netip.Prefix, 0, len(subnets))
	for _, subnet := range subnets {
		prefix, err := netip.ParsePrefix(subnet)
		if err != nil {
			return nil, fmt.Errorf("invalid Docker network subnet %q", subnet)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	indexes := []int{}
	for index := 0; index < reconcile.SubnetIndexCapacity; index++ {
		address := netip.AddrFrom4([4]byte{10, byte(204 + index/256), byte(index % 256), 0})
		slot := netip.PrefixFrom(address, 24)
		for _, prefix := range prefixes {
			if slot.Overlaps(prefix) {
				indexes = append(indexes, index)
				break
			}
		}
	}
	return indexes, nil
}
