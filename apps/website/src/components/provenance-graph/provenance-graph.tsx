import { useTranslation } from "../../i18n/locale";

import { useMemo, useState, useCallback, useRef, useEffect } from "react";
import {
  ReactFlow,
  Background,
  Controls,
  type Node,
  type Edge,
  type NodeTypes,
  type ReactFlowInstance,
  Handle,
  Position,
  EdgeLabelRenderer,
  BaseEdge,
  getStraightPath,
  type EdgeProps,
} from "@xyflow/react";
import "@xyflow/react/dist/style.css";
import dagre from "@dagrejs/dagre";
import { cn } from "cn";
import type { ThreatGraphData } from "./types";

// ── Public types ──────────────────────────────────────────────────────────────

export interface NodeClickInfo {
  nodeId: string;
  nodeName: string;
  nodeType: string;
  stageLevel?: string;
  revealAtSec?: number;
}

// ── Node variant styling ──────────────────────────────────────────────────────

const VARIANT_CONFIG = {
  tp: {
    border: "border-orange-500",
    bg: "bg-orange-500/15",
    labelColor: "text-orange-800",
    glow: "",
    dot: "bg-orange-400",
  },
  propagated: {
    border: "border-slate-500",
    bg: "bg-slate-500/10",
    labelColor: "text-slate-600",
    glow: "",
    dot: "bg-slate-400",
  },
  fp: {
    border: "border-sky-700/60",
    bg: "bg-sky-900/10",
    labelColor: "text-sky-700",
    glow: "",
    dot: "bg-sky-600/50",
  },
} as const;

const STAGE_CONFIG = {
  L1: {
    label: "L1·初始入侵",
    color: "text-red-400",
    bg: "bg-red-500/10",
    border: "border-red-500/30",
  },
  L2: {
    label: "L2·执行/凭据",
    color: "text-orange-400",
    bg: "bg-orange-500/10",
    border: "border-orange-500/30",
  },
  L3: {
    label: "L3·横向移动",
    color: "text-yellow-400",
    bg: "bg-yellow-500/10",
    border: "border-yellow-500/30",
  },
  L4: {
    label: "L4·数据外传",
    color: "text-purple-400",
    bg: "bg-purple-500/10",
    border: "border-purple-500/30",
  },
} as const;

const TYPE_ICON: Record<string, string> = {
  "1": "⚙",
  "2": "⬡",
  "3": "▤",
  "4": "⬡",
};

// ── Node component ────────────────────────────────────────────────────────────

interface ProvNodeData {
  label: string;
  nodeType: string;
  nodeDesc: string;
  nodeScore: number;
  tacticId?: string;
  tacticLabel?: string;
  tacticUncertain?: boolean;
  stageLevel?: string;
  nodeVariant?: string;
  revealAtSec?: number;
  selected?: boolean;
  [key: string]: unknown;
}

function ProvenanceNode({ data }: { data: ProvNodeData }) {
  const { t, text: i18nText } = useTranslation();

  const variant = (data.nodeVariant ??
    "propagated") as keyof typeof VARIANT_CONFIG;
  const vc = VARIANT_CONFIG[variant] ?? VARIANT_CONFIG.propagated;
  const stage = data.stageLevel as keyof typeof STAGE_CONFIG | undefined;
  const sc = stage ? STAGE_CONFIG[stage] : undefined;
  const icon = TYPE_ICON[data.nodeType] ?? "⚙";
  const isSelected = !!data.selected;

  return (
    <div
      className={cn(
        "px-2.5 py-2 border rounded-xl min-w-[130px] max-w-[180px]",
        "text-[11px] leading-tight cursor-pointer transition-colors",
        vc.border,
        vc.bg,
        vc.glow,
        isSelected && "ring-2 ring-blue-600/30",
      )}
    >
      <Handle
        type="target"
        position={Position.Top}
        className="!bg-transparent !border-0 !w-1 !h-1"
      />

      <div className="flex items-center gap-1.5 mb-1">
        <span className={cn("shrink-0 text-[13px]", vc.labelColor)}>
          {i18nText(icon)}
        </span>
        <span className={cn("font-mono font-semibold truncate", vc.labelColor)}>
          {i18nText(data.label)}
        </span>
        {i18nText(
          sc && (
            <span
              className={cn(
                "ml-auto shrink-0 text-[9px] px-1 rounded font-medium border",
                sc.color,
                sc.bg,
                sc.border,
              )}
            >
              {i18nText(stage)}
            </span>
          ),
        )}
      </div>

      <div className="text-[9px] text-muted-foreground/80 truncate">
        {i18nText(data.nodeDesc)}
      </div>

      {i18nText(
        data.tacticId && (
          <div
            className="provenance-tactic"
            title={t(
              `${data.tacticId} ${data.tacticLabel}：预设战术映射${data.tacticUncertain ? "，待核实" : ""}`,
            )}
          >
            <span>{i18nText(data.tacticId)}</span>
            <span>
              {i18nText(data.tacticLabel)}
              {i18nText(data.tacticUncertain ? " ?" : "")}
            </span>
          </div>
        ),
      )}
      {i18nText(
        data.nodeScore >= 70 && (
          <div
            className={cn(
              "text-[9px] mt-0.5 font-mono",
              variant === "tp" ? "text-orange-400" : "text-muted-foreground/60",
            )}
          >
            risk:{i18nText(data.nodeScore)}
          </div>
        ),
      )}

      <Handle
        type="source"
        position={Position.Bottom}
        className="!bg-transparent !border-0 !w-1 !h-1"
      />
    </div>
  );
}

// ── Edge component ────────────────────────────────────────────────────────────

const TACTIC_COLORS: Record<string, string> = {
  InitialAccess: "text-red-400",
  Execution: "text-orange-400",
  Persistence: "text-amber-400",
  PrivilegeEscalation: "text-yellow-400",
  Discovery: "text-sky-400",
  CredentialAccess: "text-rose-400",
  LateralMovement: "text-purple-400",
  Collection: "text-violet-400",
  Exfiltration: "text-fuchsia-400",
  C2: "text-pink-400",
};

interface ProvEdgeData {
  inferred?: boolean;
  isNew?: boolean;
  technique?: string;
  tactic?: string;
  [key: string]: unknown;
}

function TechniqueEdge({
  id,
  sourceX,
  sourceY,
  targetX,
  targetY,
  data,
}: EdgeProps & { data?: ProvEdgeData }) {
  const { text: i18nText } = useTranslation();

  const [edgePath, labelX, labelY] = getStraightPath({
    sourceX,
    sourceY,
    targetX,
    targetY,
  });
  const tactic = data?.tactic as string | undefined;
  const color = tactic
    ? (TACTIC_COLORS[tactic] ?? "text-muted-foreground")
    : "text-muted-foreground";
  const technique = data?.technique as string | undefined;

  return (
    <>
      <BaseEdge
        id={id}
        path={edgePath}
        style={{
          stroke: "rgba(249,115,22,0.35)",
          strokeWidth: 1.5,
          strokeDasharray: data?.inferred ? "5 4" : undefined,
        }}
      />
      {i18nText(
        data?.isNew && (
          <path
            className="showcase-edge-flow"
            d={edgePath}
            pathLength={1}
            fill="none"
            stroke="currentColor"
            strokeWidth={2}
            aria-hidden="true"
          />
        ),
      )}
      {i18nText(
        technique && (
          <EdgeLabelRenderer>
            <div
              style={{
                transform: `translate(-50%, -50%) translate(${labelX}px,${labelY}px)`,
                pointerEvents: "none",
              }}
              className="absolute nodrag nopan"
            >
              <span
                className={cn(
                  "text-[8px] font-mono px-1 py-0.5 rounded bg-background/80 border border-border/40",
                  color,
                )}
              >
                {i18nText(technique)}
              </span>
            </div>
          </EdgeLabelRenderer>
        ),
      )}
    </>
  );
}

// ── Stable type maps (must live outside component) ────────────────────────────

const nodeTypes: NodeTypes = { prov: ProvenanceNode };
const edgeTypes = { technique: TechniqueEdge };

// ── Dagre layout ──────────────────────────────────────────────────────────────

function layoutGraph(nodes: Node[], edges: Edge[]) {
  const g = new dagre.graphlib.Graph();
  g.setDefaultEdgeLabel(() => ({}));
  g.setGraph({ rankdir: "TB", nodesep: 24, ranksep: 24 });
  for (const n of nodes) g.setNode(n.id, { width: 160, height: 66 });
  for (const e of edges) g.setEdge(e.source, e.target);
  dagre.layout(g);
  return nodes.map((n) => {
    const pos = g.node(n.id);
    return { ...n, position: { x: pos.x - 80, y: pos.y - 33 } };
  });
}

// ── Legend ────────────────────────────────────────────────────────────────────

function GraphLegend() {
  const { t } = useTranslation();

  return (
    <div className="provenance-node-legend" aria-label={t("节点类型")}>
      <span>
        <i className="provenance-key target" />
        {t("已确认目标")}
      </span>
      <span>
        <i className="provenance-key uncertain" />
        {t("关联待核实")}
      </span>
      <span>
        <i className="provenance-key observed" />
        {t("已观察上下文")}
      </span>
    </div>
  );
}

// ── Main component ────────────────────────────────────────────────────────────

interface ProvenanceGraphProps {
  onNodeClick?: (info: NodeClickInfo | null) => void;
  /** If provided, use this graph data instead of the store's default threatGraph */
  graphData: ThreatGraphData | null;
  currentTime: number;
}

export function ProvenanceGraph({
  onNodeClick,
  graphData: threatGraph,
  currentTime,
}: ProvenanceGraphProps) {
  const { t } = useTranslation();

  const [instance, setInstance] = useState<ReactFlowInstance | null>(null);
  const [selectedNodeId, setSelectedNodeId] = useState<string | null>(null);
  const selectedNodeIdRef = useRef(selectedNodeId);
  selectedNodeIdRef.current = selectedNodeId;

  // Reset selection when graph data changes (chain switch)
  const graphId = threatGraph
    ? ((threatGraph as { threat_id?: string }).threat_id ?? "")
    : "";
  const prevGraphIdRef = useRef(graphId);
  if (prevGraphIdRef.current !== graphId) {
    prevGraphIdRef.current = graphId;
    // Use a ref to avoid triggering re-renders inside useMemo
  }

  // Build base nodes + edges (no selection)
  const { baseNodes, edges } = useMemo(() => {
    if (!threatGraph) return { baseNodes: [], edges: [] };

    const visibleNodes = threatGraph.nodes.filter(
      (n) => n.revealAtSec === undefined || n.revealAtSec <= currentTime,
    );
    const visibleNodeIds = new Set(visibleNodes.map((n) => n.id));

    const rawNodes: Node[] = visibleNodes.map((n) => ({
      id: n.id,
      type: "prov",
      position: { x: 0, y: 0 },
      data: {
        label: n.node_name,
        nodeType: n.node_type,
        nodeDesc: n.node_desc ?? "",
        nodeScore: Number(n.node_score) || 0,
        stageLevel: n.stageLevel,
        tacticId: n.tacticId,
        tacticLabel: n.tacticLabel,
        tacticUncertain: n.tacticUncertain,
        nodeVariant: n.nodeVariant ?? "propagated",
        revealAtSec: n.revealAtSec,
        selected: false,
      },
    }));

    const rawEdges: Edge[] = threatGraph.edges
      .filter(
        (e) => visibleNodeIds.has(e.source) && visibleNodeIds.has(e.target),
      )
      .map((e, i) => ({
        id: `pe-${i}`,
        source: e.source,
        target: e.target,
        type: "technique",
        data: {
          technique: e.technique,
          tactic: e.tactic,
          inferred: e.inferred,
          isNew:
            visibleNodes.find((n) => n.id === e.target)?.revealAtSec ===
            currentTime,
        },
        markerEnd: {
          type: "arrowclosed" as const,
          color: "rgba(249,115,22,0.6)",
        },
      }));

    return { baseNodes: layoutGraph(rawNodes, rawEdges), edges: rawEdges };
  }, [threatGraph, currentTime]);

  useEffect(() => {
    if (!instance) return;
    const frame = requestAnimationFrame(() => {
      void instance.fitView({ padding: 0.18, maxZoom: 0.85, duration: 0 });
    });
    return () => cancelAnimationFrame(frame);
  }, [instance, baseNodes]);

  // Apply selection (cheap — no layout recompute)
  const nodes = useMemo(
    () =>
      baseNodes.map((n) => ({
        ...n,
        data: { ...n.data, selected: n.id === selectedNodeId },
      })),
    [baseNodes, selectedNodeId],
  );

  const handleNodeClick = useCallback(
    (_: React.MouseEvent, node: Node) => {
      const d = node.data as ProvNodeData;
      const info: NodeClickInfo = {
        nodeId: node.id,
        nodeName: d.label as string,
        nodeType: d.nodeType as string,
        stageLevel: d.stageLevel as string | undefined,
        revealAtSec: d.revealAtSec as number | undefined,
      };
      const isDeselect = selectedNodeIdRef.current === node.id;
      setSelectedNodeId(isDeselect ? null : node.id);
      onNodeClick?.(isDeselect ? null : info);
    },
    [onNodeClick],
  );

  const handlePaneClick = useCallback(() => {
    setSelectedNodeId(null);
    onNodeClick?.(null);
  }, [onNodeClick]);

  if (!threatGraph) {
    return (
      <div className="h-full flex items-center justify-center text-muted-foreground text-sm">
        {t("等待溯源图数据加载...")}
      </div>
    );
  }

  return (
    <div className="showcase-provenance h-full w-full relative">
      <ReactFlow
        onInit={setInstance}
        nodesDraggable={false}
        nodesConnectable={false}
        zoomOnScroll={false}
        preventScrolling={false}
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        edgeTypes={edgeTypes}
        fitView
        fitViewOptions={{ padding: 0.18, maxZoom: 0.85 }}
        minZoom={0.2}
        maxZoom={2.5}
        proOptions={{ hideAttribution: true }}
        className="bg-background"
        onNodeClick={handleNodeClick}
        onPaneClick={handlePaneClick}
      >
        <Background gap={24} size={1} color="hsl(25 95% 53% / 0.04)" />
        <Controls className="!bg-background !border-border !shadow-sm [&>button]:!bg-background [&>button]:!border-border [&>button]:!text-foreground" />
      </ReactFlow>
      <GraphLegend />
    </div>
  );
}
