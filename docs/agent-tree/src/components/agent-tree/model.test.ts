import { describe, it, expect } from "vitest";
import { summarize, duration, flatten, type TreeAgent } from "./model";
const root: TreeAgent = {
  id: "r",
  name: "Root",
  task: "Task",
  status: "running",
  cost: 0.5,
  started: 0,
  children: [
    {
      id: "a",
      name: "A",
      task: "A",
      status: "failed",
      cost: 0.2,
      children: [
        { id: "b", name: "B", task: "B", status: "waiting", cost: 0.1 },
      ],
    },
  ],
};
describe("tree calculations", () => {
  it("includes every own cost exactly once and counts nested states", () => {
    const { cost, ...counts } = summarize(root);
    expect(cost).toBeCloseTo(0.8);
    expect(counts).toEqual({ count: 3, running: 1, failed: 1, waiting: 1 });
  });
  it("preserves preorder and stable IDs", () =>
    expect(flatten(root).map((a) => a.id)).toEqual(["r", "a", "b"]));
  it("handles missing costs", () =>
    expect(summarize({ ...root, cost: undefined, children: [] }).cost).toBe(0));
  it("formats elapsed time and freezes ended agents", () => {
    expect(duration(root, 65000)).toBe("1m 05s");
    expect(duration({ ...root, ended: 22000 }, 65000)).toBe("22s");
    expect(duration({ ...root, started: undefined }, 65000)).toBe("—");
    expect(duration(root, -100)).toBe("0s");
  });
});
