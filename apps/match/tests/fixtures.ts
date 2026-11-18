import { type Page } from "@playwright/test";

export const campaign = {
  version: 1,
  retired_scenarios: [],
  id: "l1",
  name: "春季攻防演练",
  mode: "offensive",
  state: "open",
  disclosure: "low",
  window_open_at: "2020-01-01T00:00:00Z",
  window_close_at: "2099-01-01T00:00:00Z",
  teams: [{ id: "team-a", name: "第一队" }],
  scenarios: [
    { revision_id: "rev-1", display_name: "边界门户" },
    { revision_id: "rev-2", display_name: "订单服务" },
  ],
};
export const assignments = [
  {
    assignment_id: "a1",
    seat_role: "red",
    generation: 0,
    team_id: "team-a",
    scenario_revision_id: "rev-1",
    ready_deadline_at: "2099-01-01T00:00:00Z",
    phase: "ready",
    outcome: "ready",
    active: true,
    failure_message: null,
  },
  {
    assignment_id: "a2",
    seat_role: "red",
    generation: 0,
    team_id: "team-a",
    scenario_revision_id: "rev-2",
    ready_deadline_at: "2099-01-01T00:00:00Z",
    phase: "gone",
    outcome: "destroyed",
    active: false,
    failure_message: null,
  },
];
export async function mock(page: Page, role: "admin" | "contestant" = "admin") {
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        local_registration_enabled: true,
        user: {
          id: "test-user-id",
          student_id: "test-user",
          name: "第一队",
          role,
          status: "approved",
        },
        csrf_token: "csrf-fixture",
        memberships:
          role === "contestant"
            ? [
                {
                  campaign_id: "l1",
                  team_id: "team-a",
                  campaign_name: campaign.name,
                  team_name: "第一队",
                },
              ]
            : [],
        selected:
          role === "contestant"
            ? { campaign_id: "l1", team_id: "team-a" }
            : null,
      },
    }),
  );
  await page.route("**/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    let body: unknown = {};
    if (path.endsWith("/progress")) body = { items: [], solved: 0, score: 0 };
    else if (path.endsWith("/submissions"))
      body = { items: [], complete_since: "2026-01-01T00:00:00Z" };
    else if (path === "/v1/platform/resource-history")
      body = { points: [], step_seconds: 30, contributors: [] };
    else if (path === "/v1/platform/resource-usage") body = { nodes: [] };
    else if (path === "/v1/credentials") body = { credentials: [] };
    else if (path === "/v1/contestant/campaigns")
      body = {
        campaigns: [
          {
            id: "l1",
            name: campaign.name,
            state: "open",
            joined: role === "contestant",
            assignment_count: 2,
          },
        ],
      };
    else if (path === "/v1/campaigns")
      body = {
        campaigns: [campaign, { ...campaign, id: "l2", name: "夏季演练" }],
      };
    else if (path === "/v1/campaigns/l1" || path === "/v1/campaigns/l2")
      body = { ...campaign, id: path.split("/").pop() };
    else if (path.endsWith("/assignments"))
      body = { assignments, ready_count: 1, failed_count: 0 };
    else if (path.endsWith("/matches")) body = { matches: [] };
    else if (path.endsWith("/reset-requests")) body = { requests: [] };
    else if (/^\/v1\/assignments\/[^/]+\/runtime$/.test(path))
      body = {
        assignment_id: path.split("/")[3],
        generation: 0,
        generations: [],
      };
    else if (path.endsWith("/teams/import/preview"))
      body = {
        rows: [
          { id: "2000010001", name: "张三" },
          { id: "2000010002", name: "李四" },
        ],
      };
    else if (path.endsWith("/teams/import"))
      body = { imported: 1, total: 2, failures: ["第 2 行：学号格式错误"] };
    else if (path.endsWith("/teams")) body = { teams: campaign.teams };
    else if (path === "/v1/contestant/me")
      body = {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments,
      };
    else if (path.includes("/b-score/snapshot"))
      body = {
        enabled: false,
        campaign_id: "l1",
        snapshot_at: new Date().toISOString(),
        targets: [],
        standings: [],
      };
    else if (path.includes("score"))
      return route.fulfill({
        status: 503,
        json: { error: "计分服务暂不可用" },
      });
    else if (path.includes("/sla"))
      body = { campaign_id: "l1", window_seconds: 3600, environments: [] };
    else if (path === "/v1/scenarios")
      body = {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户", difficulty: "L1" },
        ],
      };
    else if (
      path.startsWith("/v1/scenarios/") ||
      /^\/v1\/contestant\/assignments\/[^/]+\/scenario$/.test(path)
    )
      body = {
        revision_id: "rev-1",
        name: "边界门户",
        description: "保护边界服务",
        task_low: "基础任务",
        task_mid: "中档提示",
        task_high: "高档答案",
      };
    else if (path.endsWith("/package"))
      body = {
        task: "基础任务",
        wireguard_config: "[Interface]\nPrivateKey = fixture",
        assignment_id: "a1",
      };
    await route.fulfill({ json: body });
  });
}
