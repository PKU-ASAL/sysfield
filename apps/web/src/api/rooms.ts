import { createApiClient } from "./client";
import type { ConsoleSession, RoomSnapshot } from "./types";

export function getRoom(session: ConsoleSession, signal?: AbortSignal): Promise<RoomSnapshot> {
  void signal;
  const prefix = session.role === "admin" ? "/v1/admin/rooms" : "/v1/me/rooms";
  return createApiClient(session).get<RoomSnapshot>(`${prefix}/${encodeURIComponent(session.assignmentID)}`);
}
