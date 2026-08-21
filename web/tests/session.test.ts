import { describe, expect, it } from "vitest";

import { normalizeAssignmentID } from "../src/api/session";

describe("console session input", () => {
  it("removes formatting whitespace from a copied Assignment ID", () => {
    expect(normalizeAssignmentID("assignment-pilot-team-\n    small")).toBe("assignment-pilot-team-small");
  });
});
