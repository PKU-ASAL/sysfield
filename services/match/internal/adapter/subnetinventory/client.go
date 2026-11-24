// Package subnetinventory reads all configured runtime hosts' Docker IPAM
// inventories before a new generation claims its address-space slot.
package subnetinventory

import (
	"context"
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"
)

type Client struct {
	mu      sync.RWMutex // guards sources, which Replace swaps
	sources []string
	http    *http.Client
}

// New accepts an explicit JSON array of complete inventory endpoints. The empty
// configuration preserves the single-host Compose deployment. Every configured
// source is mandatory; a partial inventory must never authorize allocation.
func New(raw string) (*Client, error) {
	sources := []string{"http://resource-exporter:39892/network-subnets"}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &sources); err != nil {
			return nil, fmt.Errorf("invalid subnet inventory URL list")
		}
	}
	if len(sources) == 0 || len(sources) > 64 {
		return nil, fmt.Errorf("subnet inventory requires 1 to 64 sources")
	}
	seen := map[string]bool{}
	for _, source := range sources {
		u, err := url.Parse(source)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || seen[source] {
			return nil, fmt.Errorf("invalid or duplicate subnet inventory URL")
		}
		seen[source] = true
	}
	return &Client{sources: sources, http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// NewEmpty has no source: with no worker there is nothing that could hold a network. Replace gives it the first.
func NewEmpty() *Client {
	return &Client{http: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// Replace swaps the sources for the ones raw lists (same rules as New). On error the current sources stay.
func (c *Client) Replace(raw string) error {
	next, err := New(raw)
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.sources = next.sources
	c.mu.Unlock()
	return nil
}

func ExcludedIndexes(ctx context.Context) ([]int, error) {
	c, _ := New("")
	return c.ExcludedIndexes(ctx)
}

func (c *Client) ExcludedIndexes(ctx context.Context) ([]int, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var subnets []string
	c.mu.RLock()
	sources := c.sources
	c.mu.RUnlock()
	for i, source := range sources {
		current, err := c.read(ctx, source)
		if err != nil {
			return nil, fmt.Errorf("Docker network inventory source %d: %w", i, err)
		}
		subnets = append(subnets, current...)
	}
	return excludedIndexes(subnets)
}

func (c *Client) read(ctx context.Context, source string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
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
	return subnets, nil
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
