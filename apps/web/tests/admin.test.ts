import { afterEach, describe, expect, it, vi } from "vitest";

import { createCompetition, freezeCompetition, getRevisionTopology, publishBundle } from "../src/api/admin";
import type { ConsoleSession } from "../src/api/types";

const session: ConsoleSession = { baseURL: "https://field.test", role: "admin", token: "admin-token", assignmentID: "" };

afterEach(() => vi.unstubAllGlobals());

describe("admin API", () => {
  it("creates a competition with id and name", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ id: "comp-a", name: "comp-a", state: "draft", version: 1 }), { status: 201 });
    }));

    const competition = await createCompetition(session, "comp-a", "comp-a");

    expect(competition.state).toBe("draft");
    expect(calls[0].url).toBe("https://field.test/v1/admin/competitions");
    expect(calls[0].method).toBe("POST");
    expect(calls[0].headers.get("Idempotency-Key")).toBeTruthy();
    expect(await calls[0].text()).toBe(JSON.stringify({ id: "comp-a", name: "comp-a" }));
  });

  it("freezes with the expected version", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ id: "comp-a", state: "frozen", version: 2 }), { status: 202 });
    }));

    const competition = await freezeCompetition(session, "comp-a", 1);

    expect(competition.state).toBe("frozen");
    expect(calls[0].url).toBe("https://field.test/v1/admin/competitions/comp-a/freeze");
    expect(await calls[0].text()).toBe(JSON.stringify({ expected_version: 1 }));
  });

  it("publishes a bundle with gzip content type", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ id: "rev-1" }), { status: 201 });
    }));

    const bundle = new Blob(["bundle-bytes"], { type: "application/gzip" });
    const revision = await publishBundle(session, "campaign-L3-easy", bundle);

    expect(revision.id).toBe("rev-1");
    expect(calls[0].url).toBe("https://field.test/v1/scenarios/campaign-L3-easy/revisions/bundle");
    expect(calls[0].method).toBe("PUT");
    expect(calls[0].headers.get("Content-Type")).toBe("application/gzip");
    expect(calls[0].headers.get("Authorization")).toBe("Bearer admin-token");
  });

  it("fetches revision topology for preview", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ version: 1, nodes: [{ id: "edge", label: "Edge", kind: "docker", zone: "dmz" }], links: [] }), { status: 200 });
    }));

    const topology = await getRevisionTopology(session, "rev-1");

    expect(topology.nodes).toHaveLength(1);
    expect(topology.nodes[0].label).toBe("Edge");
    expect(calls[0].url).toBe("https://field.test/v1/admin/scenario-revisions/rev-1/topology");
    expect(calls[0].headers.get("Authorization")).toBe("Bearer admin-token");
  });
});
