import dagre from "@dagrejs/dagre";
import type {
  AssignmentSummary,
  CampaignDetail,
  FlagProgress,
} from "../../types";

export const nodeWidth = 244;
export const nodeHeight = 150;

export interface RoadmapNode {
  assignment: AssignmentSummary;
  name: string;
  parents: string[];
  unavailableParents: number;
  serverMissingParents: string[];
  ruleKnown: boolean;
  left: number;
  top: number;
}

export interface RoadmapEdge {
  source: string;
  target: string;
  path: string;
}

export function buildRoadmap(
  assignments: AssignmentSummary[],
  campaign?: CampaignDetail,
) {
  const scenarios = new Map(
    campaign?.scenarios.map((scenario) => [scenario.revision_id, scenario]),
  );
  const nodes: RoadmapNode[] = assignments.map((assignment) => {
    const scenario = scenarios.get(assignment.scenario_revision_id);
    const parents: string[] = [];
    let unavailableParents = 0;
    for (const revision of scenario?.release?.prerequisite_revision_ids ?? []) {
      const candidates = assignments.filter(
        (other) =>
          assignment.match_id &&
          other.match_id === assignment.match_id &&
          other.scenario_revision_id === revision,
      );
      if (candidates.length === 1) parents.push(candidates[0].assignment_id);
      else unavailableParents++;
    }
    return {
      assignment,
      name:
        assignment.display_name ||
        scenario?.display_name ||
        assignment.scenario_revision_id,
      parents,
      unavailableParents,
      serverMissingParents: (
        assignment.release?.missing_prerequisite_revision_ids ?? []
      ).flatMap((revision) => {
        const match = assignments.find(
          (other) =>
            assignment.match_id &&
            other.match_id === assignment.match_id &&
            other.scenario_revision_id === revision,
        );
        return match ? [match.assignment_id] : [];
      }),
      ruleKnown: !!scenario?.release,
      left: 0,
      top: 0,
    };
  });
  const graph = new dagre.graphlib.Graph()
    .setGraph({
      rankdir: "LR",
      nodesep: 36,
      ranksep: 68,
      marginx: 28,
      marginy: 36,
    })
    .setDefaultEdgeLabel(() => ({}));
  nodes.forEach((node) =>
    graph.setNode(node.assignment.assignment_id, {
      width: nodeWidth,
      height: nodeHeight,
    }),
  );
  nodes.forEach((node) =>
    node.parents.forEach((parent) =>
      graph.setEdge(parent, node.assignment.assignment_id),
    ),
  );
  const invalid = !dagre.graphlib.alg.isAcyclic(graph);
  if (invalid) graph.edges().forEach((edge) => graph.removeEdge(edge));
  dagre.layout(graph);
  nodes.forEach((node) => {
    const position = graph.node(node.assignment.assignment_id);
    node.left = position.x - nodeWidth / 2;
    node.top = position.y - nodeHeight / 2;
  });
  const edges: RoadmapEdge[] = graph.edges().map((edge) => ({
    source: edge.v,
    target: edge.w,
    path: graph
      .edge(edge)
      .points.map(
        (point: { x: number; y: number }, index: number) =>
          `${index ? "L" : "M"}${point.x},${point.y}`,
      )
      .join(" "),
  }));
  return {
    nodes,
    edges,
    invalid,
    incomplete: nodes.some(
      (node) =>
        !node.assignment.match_id ||
        !node.ruleKnown ||
        node.unavailableParents > 0,
    ),
    width: graph.graph().width ?? 0,
    height: graph.graph().height ?? 0,
  };
}

export function relatedNodes(selected: string, edges: RoadmapEdge[]) {
  const related = new Set([selected]);
  for (const direction of ["parents", "children"]) {
    const visited = new Set<string>();
    const pending = [selected];
    while (pending.length) {
      const current = pending.pop()!;
      if (visited.has(current)) continue;
      visited.add(current);
      related.add(current);
      for (const edge of edges) {
        if (direction === "parents" && edge.target === current)
          pending.push(edge.source);
        if (direction === "children" && edge.source === current)
          pending.push(edge.target);
      }
    }
  }
  return related;
}

export function progressComplete(progress?: FlagProgress) {
  return (
    !!progress &&
    progress.items.length > 0 &&
    progress.solved === progress.items.length &&
    progress.items.every((item) => item.solved)
  );
}

export function roadmapStatus(
  assignment: AssignmentSummary,
  progress?: FlagProgress,
) {
  if (assignment.release?.closing || assignment.suspend_pending)
    return { label: "正在关闭", tone: "warn" };
  if (assignment.admin_archived) return { label: "环境已归档", tone: "muted" };
  if (assignment.admin_paused) return { label: "管理员已暂停", tone: "warn" };
  if (!assignment.release) return { label: "开放状态未知", tone: "muted" };
  if (!assignment.release.available)
    return {
      label:
        assignment.release.reason === "force_closed"
          ? "管理员已关闭"
          : assignment.release.reason === "prerequisites_unsolved"
            ? "未解锁"
            : "暂不可访问",
      tone: "muted",
    };
  if (assignment.seat_role === "blue")
    return { label: "只读观测", tone: "muted" };
  if (progressComplete(progress)) return { label: "已完成", tone: "ok" };
  if (assignment.active) return { label: "当前活跃", tone: "primary" };
  return { label: "已开放", tone: "primary" };
}
