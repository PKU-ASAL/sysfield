import type { RoomEvent, RoomNode } from "../api/types";

export type PositionedNode = RoomNode & { x: number; y: number };

export function normalizeLayout(nodes: RoomNode[]): PositionedNode[] {
  if (nodes.length === 0) return [];
  if (nodes.length === 1) return [{ ...nodes[0], x: 0.5, y: 0.5 }];
  return nodes.map((node, index) => {
    const angle = (Math.PI * 2 * index) / nodes.length - Math.PI / 2;
    return { ...node, x: 0.5 + Math.cos(angle) * 0.34, y: 0.5 + Math.sin(angle) * 0.32 };
  });
}

export function applyRoomEvent(nodes: RoomNode[], event: RoomEvent): RoomNode[] {
  if (!event.node_id || !nodes.some((node) => node.id === event.node_id)) return nodes;
  return nodes.map((node) => node.id === event.node_id ? { ...node, state: event.state ?? node.state } : node);
}

export function stateColor(state: string): number {
  if (state === "ready" || state === "active") return 0x36b37e;
  if (["failed", "quarantined", "destroy_failed"].includes(state)) return 0xde5c5c;
  if (["pending", "provisioning", "initializing", "verifying", "rotating"].includes(state)) return 0xd7a640;
  return 0x7b8493;
}
