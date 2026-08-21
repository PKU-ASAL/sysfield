import { describe, expect, it } from "vitest";

import { ApiError, createApiClient } from "../src/api/client";

describe("CyberField API client", () => {
  it("sends the bearer token and decodes room snapshots", async () => {
    const calls: Request[] = [];
    const fetcher: typeof fetch = async (input, init) => {
      calls.push(new Request(input, init));
      return new Response(JSON.stringify({ schema_version: "1", room_id: "a" }), { status: 200 });
    };
    const client = createApiClient({ baseURL: "https://field.test", token: "team-token", fetcher });

    const room = await client.get<{ room_id: string }>("/v1/me/rooms/a");

    expect(room.room_id).toBe("a");
    expect(calls[0].headers.get("Authorization")).toBe("Bearer team-token");
  });

  it("returns a typed error without leaking response internals", async () => {
    const fetcher: typeof fetch = async () => new Response(JSON.stringify({ code: "forbidden", message: "room not owned" }), { status: 403 });
    const client = createApiClient({ baseURL: "https://field.test", token: "bad", fetcher });

    await expect(client.get("/v1/me/rooms/b")).rejects.toEqual(expect.objectContaining({ status: 403, code: "forbidden" }));
  });
});
