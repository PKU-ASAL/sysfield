import { describe, it, expect } from "vitest";
import { runAt } from "./demo-data";
import { flatten } from "./components/agent-tree/model";
describe("root-first simulation", () => {
  it("starts with only the root, grows children, then grandchildren", () => {
    expect(flatten(runAt(0, 0)).map((a) => a.id)).toEqual(["orchestrator"]);
    expect(flatten(runAt(6, 0)).map((a) => a.id)).toEqual([
      "orchestrator",
      "researcher",
    ]);
    expect(flatten(runAt(11, 0)).map((a) => a.id)).toEqual([
      "orchestrator",
      "researcher",
      "writer",
    ]);
    expect(flatten(runAt(14, 0)).map((a) => a.id)).toEqual([
      "orchestrator",
      "researcher",
      "scraper",
      "writer",
    ]);
    expect(flatten(runAt(29, 0))).toHaveLength(7);
  });
  it("preserves the failed attempt when the retry grows in", () => {
    const nodes = flatten(runAt(61, 0));
    expect(nodes).toHaveLength(8);
    expect(nodes.find((a) => a.id === "tester")?.status).toBe("failed");
    expect(nodes.find((a) => a.id === "tester-retry")?.status).toBe("running");
  });
});
