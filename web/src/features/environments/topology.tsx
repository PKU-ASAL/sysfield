import { useMemo } from "react";
import { ReactFlow, Background, Controls, type Node } from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import { Badge } from "../../components/ui/badge";
import type { AssignmentDetail } from "../../types";

export default function EnvironmentTopology({
  topology,
}: {
  topology: NonNullable<AssignmentDetail["topology"]>;
}) {
  const nodes = useMemo<Node[]>(
    () =>
      topology.nodes.map((node, i) => ({
        id: `${i}:${node.name}`,
        type: "default",
        position: { x: (i % 3) * 260, y: Math.floor(i / 3) * 150 },
        style: {
          width: 220,
          background: "var(--card)",
          color: "var(--card-foreground)",
          borderColor: "var(--border)",
          borderRadius: "var(--radius)",
        },
        data: {
          label: (
            <div className="flex flex-col gap-2">
              <strong>{node.name}</strong>
              <span className="font-mono text-xs">
                {node.address || "尚未分配地址"}
              </span>
              <Badge variant="secondary">{node.state || "未知"}</Badge>
            </div>
          ),
        },
      })),
    [topology],
  );
  return (
    <div className="h-80 min-w-0 rounded-lg border" aria-label="环境节点拓扑">
      <ReactFlow
        nodes={nodes}
        edges={[]}
        fitView
        nodesDraggable={false}
        nodesConnectable={false}
        minZoom={0.2}
        maxZoom={2}
        colorMode="system"
        ariaLabelConfig={{
          "controls.zoomIn.ariaLabel": "放大",
          "controls.zoomOut.ariaLabel": "缩小",
          "controls.fitView.ariaLabel": "适应画布",
        }}
      >
        <Background />
        <Controls showInteractive={false} />
      </ReactFlow>
    </div>
  );
}
