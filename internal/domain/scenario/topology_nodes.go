package scenario

import (
	"fmt"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

func ParseTopologyLogicalNodes(raw []byte) ([]string, error) {
	file, diagnostics := hclsyntax.ParseConfig(raw, "topology.hcl", hcl.Pos{Line: 1, Column: 1})
	if diagnostics.HasErrors() {
		return nil, fmt.Errorf("%w: invalid topology HCL", ErrInvalidScenarioRevision)
	}
	schema := &hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "resource", LabelNames: []string{"type", "name"}}}}
	content, _, diagnostics := file.Body.(*hclsyntax.Body).PartialContent(schema)
	if diagnostics.HasErrors() {
		return nil, fmt.Errorf("%w: invalid topology resources", ErrInvalidScenarioRevision)
	}
	nodes := make([]string, 0, len(content.Blocks))
	for _, block := range content.Blocks {
		if len(block.Labels) != 2 || block.Labels[0] != "sysbox_node" && block.Labels[0] != "sysbox_router" {
			continue
		}
		nodes = append(nodes, block.Labels[1])
	}
	return nodes, nil
}
