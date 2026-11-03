import type { ReactNode } from "react";
export type AgentStatus =
  "queued" | "running" | "waiting" | "done" | "failed" | "stopped";
export type ResolveAction = "approve" | "reject" | "retry" | "dismiss";
export interface TreeAgent {
  id: string;
  name: string;
  task: string;
  model?: string;
  /** Image URL or a React element. */
  avatar?: ReactNode;
  /** Renderable tool marks, shown as overlapping tiles. */
  tools?: ReactNode[];
  status: AgentStatus;
  ask?: string;
  error?: string;
  /** Own spend only, never pre-summed. */
  cost?: number;
  /** Optional simulated usage, never presented as measured API usage. */
  simulatedTokens?: number;
  /** Unix timestamps in milliseconds. */
  started?: number;
  ended?: number;
  children?: TreeAgent[];
}
export interface AgentTreeProps {
  root: TreeAgent;
  showMetrics?: boolean;
  showSummary?: boolean;
  showDuration?: boolean;
  collapsed?: string[];
  defaultCollapsed?: string[];
  onCollapsedChange?: (collapsed: string[]) => void;
  onResolve?: (agent: TreeAgent, action: ResolveAction) => void;
  onSelect?: (agent: TreeAgent) => void;
  now?: number;
  formatCost?: (amount: number) => string;
  title?: string;
  /** Visual treatment matching affectUI: clean cards or classic filled shells. */
  style?: "clean" | "classic";
  className?: string;
}
export const labels: Record<AgentStatus, string> = {
  queued: "待执行",
  running: "运行中",
  waiting: "待确认",
  done: "完成",
  failed: "失败",
  stopped: "停止",
};
export function flatten(root: TreeAgent): TreeAgent[] {
  return [root, ...(root.children ?? []).flatMap(flatten)];
}
export function summarize(root: TreeAgent) {
  const nodes = flatten(root);
  return {
    count: nodes.length,
    cost: nodes.reduce((n, a) => n + (a.cost ?? 0), 0),
    running: nodes.filter((a) => a.status === "running").length,
    waiting: nodes.filter((a) => a.status === "waiting").length,
    failed: nodes.filter((a) => a.status === "failed").length,
  };
}
export function duration(agent: TreeAgent, now: number) {
  if (agent.started === undefined) return "—";
  const seconds = Math.max(
    0,
    Math.floor(((agent.ended ?? now) - agent.started) / 1000),
  );
  return seconds < 60
    ? `${seconds}s`
    : `${Math.floor(seconds / 60)}m ${String(seconds % 60).padStart(2, "0")}s`;
}
