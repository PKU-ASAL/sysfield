import { describe, expect, it } from "vitest";

import { applyRoomEvent, normalizeLayout, stateColor } from "../src/phaser/roomModel";

describe("room topology model", () => {
  it("normalizes node positions inside the unit plane", () => {
    const nodes = Array.from({ length: 5 }, (_, index) => ({ id: `n${index}`, label: `Node ${index}`, kind: "service", state: "ready", generation: 1 }));
    const layout = normalizeLayout(nodes);
    expect(layout).toHaveLength(5);
    expect(layout.every((node) => node.x >= 0 && node.x <= 1 && node.y >= 0 && node.y <= 1)).toBe(true);
  });

  it("applies events without inventing missing nodes", () => {
    const nodes = [{ id: "n1", label: "Node", kind: "service", state: "ready", generation: 1 }];
    expect(applyRoomEvent(nodes, { id: "e1", type: "node.state", node_id: "missing", state: "failed", occurred_at: "2026-08-22T00:00:00Z" })).toEqual(nodes);
    expect(applyRoomEvent(nodes, { id: "e2", type: "node.state", node_id: "n1", state: "failed", occurred_at: "2026-08-22T00:00:00Z" })[0].state).toBe("failed");
  });

  it("uses a bounded state palette", () => {
    expect(stateColor("ready")).toBe(0x36b37e);
    expect(stateColor("unknown-provider-state")).toBe(0x7b8493);
  });
});
