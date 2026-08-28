import { createApiClient } from "./client";
import type { ConnectionResponse, ConsoleSession, SubmissionResponse } from "./types";

function idempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `web-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

export function createConnection(session: ConsoleSession): Promise<ConnectionResponse> {
  return createApiClient(session).post<ConnectionResponse>(
    `/v1/assignments/${encodeURIComponent(session.assignmentID)}/connection`,
    undefined,
    { "Idempotency-Key": idempotencyKey() },
  );
}

export function downloadConnectionProfile(session: ConsoleSession, connectionID: string, profileToken: string): Promise<string> {
  return createApiClient(session).postText(
    `/v1/connections/${encodeURIComponent(connectionID)}/profile`,
    { "X-CyberField-Profile-Token": profileToken },
  );
}

export function getConnection(session: ConsoleSession, connectionID: string): Promise<ConnectionResponse> {
  return createApiClient(session).get<ConnectionResponse>(`/v1/connections/${encodeURIComponent(connectionID)}`);
}

// waitForConnectionActive polls the connection until it becomes active (or
// terminates in a dead state). The profile can only be downloaded once the
// connection reaches "active".
export async function waitForConnectionActive(session: ConsoleSession, connectionID: string, timeoutMs = 30000): Promise<boolean> {
  const deadline = Date.now() + timeoutMs;
  for (;;) {
    const connection = await getConnection(session, connectionID);
    if (connection.state === "active") return true;
    if (connection.state === "failed" || connection.state === "revoked") return false;
    if (Date.now() >= deadline) return false;
    await new Promise((resolve) => setTimeout(resolve, 1000));
  }
}

export function submitCanary(session: ConsoleSession, challengeID: string, candidate: string): Promise<SubmissionResponse> {
  return createApiClient(session).post<SubmissionResponse>(
    `/v1/me/challenges/${encodeURIComponent(challengeID)}/submissions`,
    { candidate },
    { "Idempotency-Key": idempotencyKey() },
  );
}
