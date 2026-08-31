package scenario

import (
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// TopologyReferencesLocalImages reports whether the topology declares any
// image backed by a local file (rootfs/qcow2) rather than an OCI registry.
// Such scenarios cannot be published to a remote host, whose Sysbox cannot
// read the local file. Unparsable input reports false: the publish path
// validates topology separately and reports a better error there.
func TopologyReferencesLocalImages(raw []byte) bool {
	file, diagnostics := hclsyntax.ParseConfig(raw, "topology.hcl", hcl.Pos{Line: 1, Column: 1})
	if diagnostics.HasErrors() {
		return false
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return false
	}
	for _, block := range body.Blocks {
		if block.Type != "resource" || len(block.Labels) != 2 || block.Labels[0] != "sysbox_image" {
			continue
		}
		attribute, ok := block.Body.Attributes["kind"]
		if !ok {
			continue
		}
		value, valueDiagnostics := attribute.Expr.Value(nil)
		if valueDiagnostics.HasErrors() || value.Type() != cty.String {
			continue
		}
		switch value.AsString() {
		case "rootfs", "qcow2":
			return true
		}
	}
	return false
}
