export interface ThreatNode {
  id: string;
  node_name: string;
  node_type: string; // "1"=process, "2"=network, "3"=file, "4"=registry
  node_score?: string;
  tacticId?: string;
  tacticLabel?: string;
  tacticUncertain?: boolean;
  node_desc?: string;
  /** Seconds from exercise start when this node should appear in the provenance graph */
  revealAtSec?: number;
  /** Attack stage level for visual grouping */
  stageLevel?: "L1" | "L2" | "L3" | "L4";
  /** Node classification: tp=confirmed malicious, propagated=suspicious, fp=benign context */
  nodeVariant?: "tp" | "propagated" | "fp";
}

export interface ThreatEdge {
  inferred?: boolean;
  source: string;
  target: string;
  technique?: string;
  syscall?: string;
  tactic?: string;
  timestamp?: string;
}

export interface ThreatGraphData {
  threat_id: string;
  nodes: ThreatNode[];
  edges: ThreatEdge[];
  max_depth: number;
  metadata: {
    status: string;
    severity: string;
  };
}
