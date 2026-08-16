package workflow

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

const dynamicInstanceCIDR = "${CYBERFIELD_INSTANCE_CIDR}"

type TopologyNetworkReport struct {
	Static  []netip.Prefix
	Dynamic bool
}

// ValidateTopologyNetworks validates only sysbox_network cidr attributes. Unknown
// expressions are rejected deliberately so publish and resolve fail closed.
func ValidateTopologyNetworks(raw []byte, pool netip.Prefix, reserved []netip.Prefix) (TopologyNetworkReport, error) {
	if !pool.IsValid() || !pool.Addr().Is4() || pool != pool.Masked() {
		return TopologyNetworkReport{}, fmt.Errorf("invalid CyberField address pool %s", pool)
	}
	for _, prefix := range reserved {
		if !prefix.IsValid() || !prefix.Addr().Is4() || prefix != prefix.Masked() {
			return TopologyNetworkReport{}, fmt.Errorf("invalid reserved platform network %s", prefix)
		}
		if prefix.Overlaps(pool) {
			return TopologyNetworkReport{}, fmt.Errorf("reserved platform network %s overlaps CyberField address pool %s", prefix, pool)
		}
	}
	file, diags := hclsyntax.ParseConfig(raw, "topology.hcl", hcl.Pos{Line: 1, Column: 1})
	if diags.HasErrors() {
		return TopologyNetworkReport{}, fmt.Errorf("invalid topology HCL: %s", diags.Error())
	}
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "resource", LabelNames: []string{"type", "name"}}}}
	content, _, diags := file.Body.(*hclsyntax.Body).PartialContent(schema)
	if diags.HasErrors() {
		return TopologyNetworkReport{}, fmt.Errorf("invalid topology HCL: %s", diags.Error())
	}
	report := TopologyNetworkReport{}
	for _, block := range content.Blocks {
		if len(block.Labels) < 1 || block.Labels[0] != "sysbox_network" {
			continue
		}
		attrs, diags := block.Body.(*hclsyntax.Body).JustAttributes()
		if diags.HasErrors() {
			return report, fmt.Errorf("network %q: %s", block.Labels[1], diags.Error())
		}
		attr, ok := attrs["cidr"]
		if !ok {
			return report, fmt.Errorf("network %q missing cidr", block.Labels[1])
		}
		text := strings.TrimSpace(string(raw[attr.Expr.Range().Start.Byte:attr.Expr.Range().End.Byte]))
		if text == dynamicInstanceCIDR || text == `"${CYBERFIELD_INSTANCE_CIDR}"` {
			if report.Dynamic {
				return report, fmt.Errorf("network %q duplicates dynamic CyberField CIDR", block.Labels[1])
			}
			report.Dynamic = true
			continue
		}
		value, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || !value.IsKnown() || value.Type().IsCapsuleType() || value.Type().FriendlyName() != "string" {
			return report, fmt.Errorf("network %q has unsupported cidr expression", block.Labels[1])
		}
		prefix, err := netip.ParsePrefix(value.AsString())
		if err != nil || !prefix.IsValid() || !prefix.Addr().Is4() || prefix != prefix.Masked() {
			return report, fmt.Errorf("network %q has invalid cidr", block.Labels[1])
		}
		for _, p := range append(append([]netip.Prefix{}, report.Static...), reserved...) {
			if prefix.Overlaps(p) {
				return report, fmt.Errorf("network %q cidr %s overlaps %s", block.Labels[1], prefix, p)
			}
		}
		if prefix.Overlaps(pool) {
			return report, fmt.Errorf("network %q cidr %s overlaps CyberField address pool %s", block.Labels[1], prefix, pool)
		}
		report.Static = append(report.Static, prefix)
	}
	return report, nil
}
