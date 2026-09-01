import { createApiClient } from "./client";
import type { ConsoleSession } from "./types";

export type CompetitionState = "draft" | "frozen" | "preparing" | "ready" | "running" | "ended" | "archived" | "failed" | "aborting" | "aborted" | "discarded";
export type PreparationStage = "pending" | "provisioning" | "initializing" | "verifying" | "ready" | "failed" | "replacing" | "destroyed";

export type Competition = { id: string; name: string; state: CompetitionState; version: number; kind?: string; updated_at?: string };
export type Team = { id: string; name: string; access_token?: string };
export type Challenge = { id: string; name: string; revision_id: string };
export type Revision = { id: string };
export type ScenarioRevision = { id: string; scenario_id: string; provider: string; source: string; digest: string; created_at?: string };
export type Preparation = { id: string; competition_id: string; state: string; expected_items: number; version: number };
export type PreparationItem = { id: string; team_id: string; challenge_id: string; sandbox_id: string; stage: PreparationStage; failure_message?: string; attempt: number };
export type PreparationView = { preparation: Preparation; items: PreparationItem[] };
export type PreflightReport = { id: string; checks: { name: string; state: string; challenge_id?: string; action?: string }[] };

function idempotencyKey(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) return crypto.randomUUID();
  return `admin-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

function post(session: ConsoleSession) {
  return <T>(path: string, body?: unknown) =>
    createApiClient(session).post<T>(path, body, { "Idempotency-Key": idempotencyKey() });
}

// Scenario bundle publication: the admin uploads a pre-built gzip bundle.
export function publishBundle(session: ConsoleSession, scenarioID: string, bundle: Blob): Promise<Revision> {
  const baseURL = session.baseURL.replace(/\/$/, "") + "/";
  const url = `${baseURL}v1/scenarios/${encodeURIComponent(scenarioID)}/revisions/bundle`;
  return fetch(url, {
    method: "PUT",
    headers: { "Content-Type": "application/gzip", Authorization: `Bearer ${session.token}` },
    body: bundle,
  }).then(async (response) => {
    const payload = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(payload.message ?? `发布失败 (${response.status})`);
    return payload as Revision;
  });
}

export function createCompetition(session: ConsoleSession, id: string, name: string, kind?: string) {
  return post(session)<Competition>("/v1/admin/competitions", { id, name, kind });
}

export function getCompetition(session: ConsoleSession, id: string) {
  return createApiClient(session).get<Competition>(`/v1/admin/competitions/${encodeURIComponent(id)}`);
}

export function listCompetitions(session: ConsoleSession) {
  return createApiClient(session).get<{ competitions: Competition[] }>("/v1/admin/competitions");
}

export function listScenarios(session: ConsoleSession) {
  return createApiClient(session).get<{ scenarios: ScenarioRevision[] }>("/v1/admin/scenarios");
}

export function createTeam(session: ConsoleSession, id: string, name: string) {
  return post(session)<Team>("/v1/admin/teams", { id, name });
}

export function createChallenge(session: ConsoleSession, id: string, name: string, revisionID: string) {
  return post(session)<Challenge>("/v1/admin/challenges", { id, name, revision_id: revisionID, preparation_lane: "default" });
}

export function addTeamToCompetition(session: ConsoleSession, competitionID: string, teamID: string, version: number) {
  return post(session)(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/teams`, { id: teamID, expected_version: version });
}

export function addChallengeToCompetition(session: ConsoleSession, competitionID: string, challengeID: string, version: number) {
  return post(session)(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/challenges`, { id: challengeID, expected_version: version });
}

export function freezeCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/freeze`, { expected_version: version });
}

export function runPreflight(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<PreflightReport>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/preflight/run`, { expected_version: version });
}

export function beginPreparation(session: ConsoleSession, competitionID: string, version: number, preflightID: string) {
  return post(session)<Preparation>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/prepare`, { expected_version: version, preflight_id: preflightID });
}

export function getPreparation(session: ConsoleSession, competitionID: string, preparationID: string) {
  return createApiClient(session).get<PreparationView>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/preparations/${encodeURIComponent(preparationID)}`);
}

export function getCurrentPreparation(session: ConsoleSession, competitionID: string) {
  return createApiClient(session).get<Preparation>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/preparation`);
}

export function abortPreparation(session: ConsoleSession, competitionID: string, preparationID: string, expectedCompetitionVersion: number, expectedPreparationVersion: number, reason: string) {
  return post(session)<{ competition: Competition; preparation: Preparation }>(
    `/v1/admin/competitions/${encodeURIComponent(competitionID)}/preparations/${encodeURIComponent(preparationID)}/abort`,
    { expected_competition_version: expectedCompetitionVersion, expected_preparation_version: expectedPreparationVersion, reason }
  );
}

export function readyCompetition(session: ConsoleSession, competitionID: string, version: number, preparationID: string) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/ready`, { expected_version: version, preparation_id: preparationID });
}

export function openCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/open`, { expected_version: version });
}

export function endCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/end`, { expected_version: version });
}

export function destroyCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/destroy`, { expected_version: version });
}

export function discardCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/discard`, { expected_version: version });
}

export function archiveCompetition(session: ConsoleSession, competitionID: string, version: number) {
  return post(session)<Competition>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/archive`, { expected_version: version, clean: true });
}

export type TopologyNode = { id: string; label: string; kind: string; zone: string };
export type TopologyLink = { id: string; source: string; target: string };
export type RevisionTopology = { version: number; nodes: TopologyNode[]; links: TopologyLink[] };

export function getRevisionTopology(session: ConsoleSession, revisionID: string) {
  return createApiClient(session).get<RevisionTopology>(`/v1/admin/scenario-revisions/${encodeURIComponent(revisionID)}/topology`);
}

export type Assignment = { id: string; team_id: string; challenge_id: string; sandbox_id: string; created_at?: string };

export function listAssignments(session: ConsoleSession) {
  return createApiClient(session).get<{ assignments: Assignment[] }>("/v1/admin/assignments");
}

export function listCompetitionAssignments(session: ConsoleSession, competitionID: string) {
  return createApiClient(session).get<{ assignments: Assignment[] }>(`/v1/admin/competitions/${encodeURIComponent(competitionID)}/assignments`);
}

export type RotateTeamTokenResponse = { id: string; access_token: string };

export function rotateTeamToken(session: ConsoleSession, teamID: string) {
  return createApiClient(session).post<RotateTeamTokenResponse>(`/v1/admin/teams/${encodeURIComponent(teamID)}/rotate-token`);
}
