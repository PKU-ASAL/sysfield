export type RoomNode = { id: string; label: string; kind: string; state: string; generation: number };
export type RoomLink = { id: string; source: string; target: string; state?: string };
export type RoomEvent = { id: string; type: string; node_id?: string; state?: string; occurred_at: string };
export type ObservationReference = { id: string; kind: string; state: string; summary?: string };
export type RoomSnapshot = {
  schema_version: "1";
  room_id: string;
  assignment_id: string;
  challenge_id: string;
  revision: string;
  topology: { nodes: RoomNode[]; links: RoomLink[] };
  events: RoomEvent[];
  capabilities: Record<string, boolean>;
  observation_refs?: ObservationReference[];
  last_observed_at?: string;
};

export type ConsoleRole = "team" | "admin";
export type ConsoleSession = { baseURL: string; role: ConsoleRole; token: string; assignmentID: string };

export type ConnectionResponse = {
  id: string;
  assignment_id: string;
  sandbox_id: string;
  state: string;
  expires_at: string;
  profile_token?: string;
};

export type SubmissionResponse = {
  id: string;
  assignment_id: string;
  challenge_id: string;
  state: string;
  created_at: string;
};
