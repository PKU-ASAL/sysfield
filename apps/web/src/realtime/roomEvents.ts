import type { ConsoleSession, RoomSnapshot } from "../api/types";

export function parseSSEBlock(block: string): { id?: string; event?: string; data?: string } {
  const result: { id?: string; event?: string; data?: string } = {};
  const data: string[] = [];
  for (const line of block.split("\n")) {
    if (line.startsWith("id:")) result.id = line.slice(3).trim();
    else if (line.startsWith("event:")) result.event = line.slice(6).trim();
    else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
  }
  if (data.length) result.data = data.join("\n");
  return result;
}

export async function streamRoomEvents(session: ConsoleSession, options: { signal: AbortSignal; lastEventID?: string; onSnapshot: (room: RoomSnapshot, id?: string) => void; onDegraded: () => void }) {
  const prefix = session.role === "admin" ? "/v1/admin/rooms" : "/v1/me/rooms";
  const headers: Record<string, string> = { Accept: "text/event-stream", Authorization: `Bearer ${session.token}` };
  if (options.lastEventID) headers["Last-Event-ID"] = options.lastEventID;
  const response = await fetch(new URL(`${prefix}/${encodeURIComponent(session.assignmentID)}/events`, `${session.baseURL.replace(/\/$/, "")}/`), { headers, signal: options.signal });
  if (!response.ok || !response.body) throw new Error(`stream failed: ${response.status}`);
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
  let buffer = "";
  while (true) {
    const { value, done } = await reader.read();
    if (done) return;
    buffer += value.replace(/\r\n/g, "\n");
    let boundary = buffer.indexOf("\n\n");
    while (boundary >= 0) {
      const event = parseSSEBlock(buffer.slice(0, boundary));
      buffer = buffer.slice(boundary + 2);
      if (event.event === "snapshot" && event.data) {
        try { options.onSnapshot(JSON.parse(event.data) as RoomSnapshot, event.id); }
        catch { /* 忽略畸形快照，保持流存活 */ }
      }
      if (event.event === "degraded") options.onDegraded();
      boundary = buffer.indexOf("\n\n");
    }
  }
}
