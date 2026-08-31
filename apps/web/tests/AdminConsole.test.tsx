import { StrictMode } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { AdminConsole } from "../src/app/AdminConsole";
import type { ConsoleSession } from "../src/api/types";

// 幂等守卫回归测试：StrictMode 下 mount 时 effect 会跑两次，
// 但点一次「试跑」只能触发一次 createCompetition(kind=trial)。
const mocks = vi.hoisted(() => ({
  addChallengeToCompetition: vi.fn(async () => {}),
  addTeamToCompetition: vi.fn(async () => {}),
  archiveCompetition: vi.fn(async () => ({ id: "c", name: "c", state: "archived", version: 1 })),
  beginPreparation: vi.fn(async () => ({ id: "prep-1", competition_id: "c", state: "preparing", expected_items: 1 })),
  createChallenge: vi.fn(async (_session: ConsoleSession, id: string, name: string, revisionID: string) => ({ id, name, revision_id: revisionID })),
  createCompetition: vi.fn(async (_session: ConsoleSession, id: string, _name: string, kind?: string) => ({ id, name: id, state: "draft", version: 1, kind })),
  createTeam: vi.fn(async (_session: ConsoleSession, id: string, name: string) => ({ id, name })),
  destroyCompetition: vi.fn(async () => {}),
  endCompetition: vi.fn(async () => ({ id: "c", name: "c", state: "ended", version: 1 })),
  freezeCompetition: vi.fn(async () => ({ id: "c", name: "c", state: "frozen", version: 2 })),
  getCompetition: vi.fn(async (_session: ConsoleSession, id: string) => ({ id, name: id, state: "draft", version: 1, kind: "trial" })),
  getCurrentPreparation: vi.fn(async () => ({ id: "prep-1", competition_id: "c", state: "preparing", expected_items: 1 })),
  getPreparation: vi.fn(async () => ({ preparation: { id: "prep-1", competition_id: "c", state: "preparing", expected_items: 1 }, items: [] })),
  listCompetitionAssignments: vi.fn(async () => ({ assignments: [] })),
  listCompetitions: vi.fn(async () => ({ competitions: [] })),
  listScenarios: vi.fn(async () => ({
    scenarios: [{ id: "rev-1", scenario_id: "campaign-L3-easy", provider: "bundle", source: "bundle", digest: "d1", created_at: "2026-01-01T00:00:00Z" }],
  })),
  openCompetition: vi.fn(async () => ({ id: "c", name: "c", state: "running", version: 1 })),
  publishBundle: vi.fn(async () => ({ id: "rev-2" })),
  readyCompetition: vi.fn(async () => ({ id: "c", name: "c", state: "ready", version: 1 })),
  runPreflight: vi.fn(async () => ({ id: "pf-1", checks: [{ name: "ok", state: "passed" }] })),
  getRevisionTopology: vi.fn(async () => ({ version: 1, nodes: [], links: [] })),
  rotateTeamToken: vi.fn(async () => ({ id: "team-a", access_token: "tok" })),
}));

vi.mock("../src/api/admin", () => mocks);

const session: ConsoleSession = { baseURL: "https://field.test", role: "admin", token: "admin-token", assignmentID: "" };

beforeEach(() => {
  vi.clearAllMocks();
});

describe("AdminConsole 试跑", () => {
  it("点一次「试跑」只触发一次 createCompetition（kind=trial）", async () => {
    render(
      <StrictMode>
        <AdminConsole session={session} onExit={() => {}} />
      </StrictMode>,
    );

    const trialButton = await screen.findByRole("button", { name: "试跑" });
    fireEvent.click(trialButton);

    await waitFor(() => {
      expect(mocks.createCompetition).toHaveBeenCalledTimes(1);
    });

    expect(mocks.createCompetition).toHaveBeenCalledWith(
      session,
      expect.stringMatching(/^trial-campaign-L3-easy-\d+$/),
      expect.stringMatching(/^trial-campaign-L3-easy-\d+$/),
      "trial",
    );
  });
});
