import { describe, expect, it } from "vitest";
import { parseSSEBlock } from "../src/realtime/roomEvents";

describe("room event stream", () => {
  it("parses an SSE snapshot without treating comments as data", () => {
    expect(parseSSEBlock("id: abc\nevent: snapshot\ndata: {\"room_id\":\"a\"}\n: keepalive")).toEqual({ id: "abc", event: "snapshot", data: "{\"room_id\":\"a\"}" });
  });
});
