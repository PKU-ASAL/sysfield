import { afterEach, describe, expect, it, vi } from "vitest";

import { createConnection, downloadConnectionProfile, submitCanary, waitForConnectionActive } from "../src/api/actions";
import type { ConsoleSession } from "../src/api/types";

const session: ConsoleSession = { baseURL: "https://field.test", role: "team", token: "team-token", assignmentID: "assignment-a" };

afterEach(() => vi.unstubAllGlobals());

describe("room actions", () => {
  it("submits a canary to the challenge endpoint with an idempotency key", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ id: "sub-1", assignment_id: "assignment-a", challenge_id: "challenge-a", state: "accepted", created_at: "2026-08-27T00:00:00Z" }), { status: 200 });
    }));

    const result = await submitCanary(session, "challenge-a", "canary{x}");

    expect(result.state).toBe("accepted");
    expect(calls[0].url).toBe("https://field.test/v1/me/challenges/challenge-a/submissions");
    expect(calls[0].method).toBe("POST");
    expect(calls[0].headers.get("Idempotency-Key")).toBeTruthy();
    expect(await calls[0].text()).toBe(JSON.stringify({ candidate: "canary{x}" }));
  });

  it("creates a connection for the assignment", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ id: "conn-1", assignment_id: "assignment-a", state: "configuring", profile_token: "tok" }), { status: 202 });
    }));

    const connection = await createConnection(session);

    expect(connection.id).toBe("conn-1");
    expect(calls[0].url).toBe("https://field.test/v1/assignments/assignment-a/connection");
    expect(calls[0].method).toBe("POST");
    expect(calls[0].headers.get("Idempotency-Key")).toBeTruthy();
  });

  it("downloads a profile with the profile-token header", async () => {
    const calls: Request[] = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push(new Request(input, init));
      return new Response("[Interface]\nPrivateKey = abc", { status: 200 });
    }));

    const profile = await downloadConnectionProfile(session, "conn-1", "tok");

    expect(profile).toContain("[Interface]");
    expect(calls[0].url).toBe("https://field.test/v1/connections/conn-1/profile");
    expect(calls[0].method).toBe("POST");
    expect(calls[0].headers.get("X-CyberField-Profile-Token")).toBe("tok");
  });

  it("resolves active connections without polling", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ id: "conn-1", state: "active" }), { status: 200 })));

    await expect(waitForConnectionActive(session, "conn-1")).resolves.toBe(true);
  });

  it("gives up on a failed connection", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ id: "conn-1", state: "failed" }), { status: 200 })));

    await expect(waitForConnectionActive(session, "conn-1")).resolves.toBe(false);
  });
});
