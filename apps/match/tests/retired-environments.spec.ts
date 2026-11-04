import { test, expect, type Page } from "@playwright/test";
import { mock, campaign, assignments } from "./fixtures";

const current = [
  assignments[0],
  { ...assignments[0], assignment_id: "a2", scenario_revision_id: "rev-2" },
];
const old = {
  ...assignments[0],
  assignment_id: "old",
  scenario_revision_id: "rev-old",
  retired: true,
  active: false,
};
const detail = {
  ...campaign,
  retired_scenarios: [
    {
      revision_id: "rev-old",
      display_name: "已移除的门户",
      cleanup_state: "pending",
    },
  ],
};

test("removed environment explains legacy abandonment as removal rather than campaign archive", async ({
  page,
}) => {
  await setup(page);
  const message = "campaign archived before assignment completed";
  await page.route("**/v1/assignments/old", (r) =>
    r.fulfill({
      json: {
        ...old,
        campaign_id: "l1",
        phase: "gone",
        outcome: "failed",
        failure_class: "abandoned",
        failure_message: message,
        conditions: [],
        topology: null,
        events: [
          {
            occurred_at: "2026-10-15T00:00:00Z",
            actor: "reconciler",
            from_phase: "gone",
            to_phase: "failed",
            reason: "abandoned",
            message,
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/old");
  await expect(
    page.getByText("赛题已移除，环境准备已终止。", { exact: true }).first(),
  ).toBeVisible();
  await expect(page.getByText(/campaign archived/)).toHaveCount(0);
  await expect(
    page.getByRole("list", { name: "生命周期时间线" }),
  ).toContainText("赛题已移除，环境准备已终止。");
});

test("genuine archive and runtime failures remain failures without exposing internal text", async ({
  page,
}) => {
  await setup(page);
  let retired = false;
  await page.route("**/v1/assignments/old", (r) =>
    r.fulfill({
      json: {
        ...old,
        retired,
        campaign_id: "l1",
        phase: "gone",
        outcome: "failed",
        failure_class: retired ? "assertion_failed" : "abandoned",
        failure_message: retired
          ? "database probe failed"
          : "campaign archived before assignment completed",
        conditions: [],
        events: [],
        topology: null,
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/old");
  await expect(page.getByText("操作失败", { exact: true })).toBeVisible();
  await expect(
    page.getByText(/campaign archived before assignment completed/),
  ).toHaveCount(0);
  retired = true;
  await page.getByRole("button", { name: "刷新环境详情" }).click();
  await expect(page.getByText("操作失败", { exact: true })).toBeVisible();
  await expect(page.getByText(/database probe failed/)).toHaveCount(0);
  await expect(
    page.getByText("赛题已移除，环境准备已终止。", { exact: true }),
  ).toHaveCount(0);
});

async function setup(page: Page) {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (r) => r.fulfill({ json: detail }));
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: { assignments: [...current, old], ready_count: 2, failed_count: 0 },
    }),
  );
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          {
            id: "m1",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 2,
            environments: [...current, old].map((a, ordinal) => ({
              assignment_id: a.assignment_id,
              scenario_revision_id: a.scenario_revision_id,
              ordinal,
              retired: "retired" in a && a.retired,
            })),
          },
        ],
      },
    }),
  );
}

test("removed environments are hidden and history does not change readiness", async ({
  page,
}) => {
  await setup(page);
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.getByText("2 / 2", { exact: true })).toBeVisible();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(3);
  const history = page.getByRole("checkbox", { name: "显示已移除环境" });
  await expect(history).not.toBeChecked();
  await history.check();
  const row = page.getByRole("row").filter({ hasText: "已移除的门户" });
  await expect(row.getByText("已移除", { exact: true })).toBeVisible();
  await expect(page.getByText("未命名赛题")).toHaveCount(0);
  await expect(summary.getByText("2 / 2", { exact: true })).toBeVisible();
  await row.getByRole("button", { name: /更多操作/ }).click();
  await expect(page.getByRole("menuitem", { name: "查看详情" })).toBeVisible();
  await expect(page.getByRole("menuitem", { name: /重置/ })).toHaveCount(0);
  await page.keyboard.press("Escape");
  await page.getByRole("combobox", { name: "环境阶段" }).click();
  await page.getByRole("option", { name: "已移除", exact: true }).click();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(2);
  await expect(row).toBeVisible();
});

test("Match lists exclude retired environments and inactive ready outcomes", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          current[0],
          { ...current[1], active: false, phase: "gone" },
          old,
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/matches");
  const group = page.getByRole("button", { name: /第一队.*2 道题 · 1 就绪/ });
  await expect(group).toBeVisible();
  await group.click();
  await expect(page.getByRole("link", { name: "查看环境" })).toHaveCount(2);
  await expect(
    page.getByRole("checkbox", { name: "显示已移除环境" }),
  ).toHaveCount(0);
  await expect(page.getByText("已移除的门户", { exact: true })).toHaveCount(0);
  await expect(page.getByText("已移除", { exact: true })).toHaveCount(0);
  await expect(group).toBeVisible();
});

for (const state of ["open", "committed"]) {
  test(`historical detail in ${state} has its name and no activation or reset controls`, async ({
    page,
  }) => {
    await setup(page);
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({ json: { ...detail, state } }),
    );
    await page.route("**/v1/assignments/old", (r) =>
      r.fulfill({
        json: {
          ...old,
          campaign_id: "l1",
          phase: "queued",
          outcome: null,
          conditions: [],
          topology: null,
          events: [
            {
              occurred_at: "2026-09-15T00:00:00Z",
              actor: "admin",
              from_phase: "inactive",
              to_phase: "retired",
              reason: "scenario_retired",
              message: "keep",
            },
          ],
        },
      }),
    );
    await page.route("**/v1/assignments/old/reset-requests", (r) =>
      r.fulfill({
        json: {
          requests: [
            {
              id: "r1",
              status: "awaiting_approval",
              reason: "旧申请",
              old_generation: 0,
            },
          ],
        },
      }),
    );
    await page.goto("/match/admin/campaigns/l1/environments/old");
    await expect(page.getByText("已移除的门户", { exact: true })).toBeVisible();
    await expect(page.getByText("已移除", { exact: true })).toBeVisible();
    await expect(page.getByText("准备截止", { exact: false })).toHaveCount(0);
    await expect(page.getByText("环境尚未启动")).toHaveCount(0);
    await expect(page.getByText("环境待开赛")).toHaveCount(0);
    await expect(page.getByText(/等待红队激活/)).toHaveCount(0);
    await expect(
      page.getByRole("button", { name: /批准重置|提交重置申请|拒绝/ }),
    ).toHaveCount(0);
    await expect(page.getByText("旧申请", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("list", { name: "生命周期时间线" }),
    ).toContainText("scenario_retired");
  });
}

test("retirement excludes stale ready, failed and queued records from all metrics", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          current[0],
          { ...current[1], phase: "gone" },
          { ...old, active: true },
          {
            ...old,
            assignment_id: "old-failed",
            active: true,
            phase: "failed",
            outcome: "failed",
            failure_class: "assertion_failed",
          },
          {
            ...old,
            assignment_id: "old-timeout",
            active: true,
            phase: "failed",
            outcome: "failed",
            failure_class: "timeout",
          },
          {
            ...old,
            assignment_id: "old-queued",
            phase: "queued",
            outcome: null,
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.getByText("1 / 2", { exact: true })).toBeVisible();
  await expect(summary.getByText("0", { exact: true })).toHaveCount(3);
  await expect(summary.getByText(/等待红队激活/)).toHaveCount(0);
});

test("re-imported revisions keep distinct history rows and names", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          ...current,
          { ...old, scenario_revision_id: "rev-1" },
          { ...old, assignment_id: "older", scenario_revision_id: "rev-1" },
          {
            ...old,
            assignment_id: "unknown",
            scenario_revision_id: "rev-missing",
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(3);
  await page.getByRole("checkbox", { name: "显示已移除环境" }).check();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(6);
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toHaveCount(3);
  const historical = page.getByRole("row").filter({ hasText: "已移除" });
  await expect(historical).toHaveCount(3);
  await expect(historical.filter({ hasText: "rev-missing" })).toHaveCount(1);
  for (const id of ["old", "older", "unknown"]) {
    const menu = page
      .getByRole("row")
      .filter({ hasText: id === "unknown" ? "rev-missing" : "边界门户" });
    // Each incarnation keeps its own assignment ID in the detail link.
    const index = id === "old" ? 1 : id === "older" ? 2 : 0;
    await menu
      .nth(index)
      .getByRole("button", { name: /更多操作/ })
      .click();
    await expect(
      page.getByRole("menuitem", { name: "查看详情" }),
    ).toHaveAttribute("href", `/match/admin/campaigns/l1/environments/${id}`);
    await page.keyboard.press("Escape");
    await expect(page.getByRole("menuitem", { name: "查看详情" })).toHaveCount(
      0,
    );
  }
});

test("Matches with only retired environments keep an empty current inventory", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          {
            id: "m1",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "old",
                scenario_revision_id: "rev-old",
                ordinal: 0,
                retired: true,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /第一队.*0 道题 · 0 就绪/ }).click();
  await expect(page.getByText("暂无环境", { exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "查看环境" })).toHaveCount(0);
  await expect(
    page.getByRole("checkbox", { name: "显示已移除环境" }),
  ).toHaveCount(0);
});

test("retired memberships do not disable re-imported revisions in pairing creation", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...detail,
        mode: "adversarial",
        teams: [...campaign.teams, { id: "blue", name: "蓝队" }],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          {
            id: "m1",
            campaign_id: "l1",
            red_team_id: "team-a",
            blue_team_id: "blue",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "old",
                scenario_revision_id: "rev-1",
                ordinal: 0,
                retired: true,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: "新建对局" }).click();
  await page.locator('[data-slot="select-trigger"]').first().click();
  await page.getByRole("option", { name: "第一队" }).click();
  await expect(page.getByRole("checkbox", { name: /边界门户/ })).toBeEnabled();
  await expect(page.getByRole("checkbox", { name: /边界门户/ })).toBeChecked();
});

test("competitor Match page hides removed scenarios even in a stale response", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (r) => r.fulfill({ json: detail }));
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [...current, old],
      },
    }),
  );
  await page.goto("/match/campaigns/l1/challenges");
  await expect(
    page.getByText("边界门户", { exact: true }).first(),
  ).toBeVisible();
  await expect(page.getByText("已移除的门户", { exact: true })).toHaveCount(0);
  await expect(page.getByText(/已移除.*历史/)).toHaveCount(0);
  await expect(page.getByText("rev-old", { exact: true })).toHaveCount(0);
});

test("preparation uses the current roster when an obsolete assignment lacks a retired flag", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          { ...current[0], phase: "converging", outcome: null },
          current[1],
          { ...old, retired: false, active: true },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  await expect(
    page
      .getByRole("region", { name: "环境准备" })
      .getByText("1 / 2", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table").getByRole("row")).toHaveCount(3);
});

test("preparation distinguishes scenario count from team environment count", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          current[0],
          { ...current[1], active: false, phase: "queued", outcome: null },
          {
            ...current[0],
            assignment_id: "team-b-rev-1",
            team_id: "team-b",
            phase: "converging",
            outcome: null,
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.getByText("1 / 3", { exact: true })).toBeVisible();
  await expect(
    summary.getByText("2 道赛题 · 3 个队伍环境", { exact: true }),
  ).toBeVisible();
});

test("removed competitor routes cannot open challenge or observation workspaces", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          old,
          { ...old, assignment_id: "old-blue", seat_role: "blue" },
        ],
      },
    }),
  );
  const requests: string[] = [];
  page.on("request", (r) => {
    if (
      r.url().includes("/v1/") &&
      (r.url().includes("/observations/") || r.url().includes("/progress"))
    )
      requests.push(r.url());
  });
  await page.goto("/match/campaigns/l1/challenges/old");
  await expect(page.getByText("没有参赛席位", { exact: true })).toBeVisible();
  await page.goto("/match/campaigns/l1/observations/old-blue");
  await expect(page.getByText("没有观测席位", { exact: true })).toBeVisible();
  expect(requests).toEqual([]);
});

test("polling removes a scenario from current metrics while retaining completed history", async ({
  page,
}) => {
  await page.clock.install();
  await setup(page);
  let stage = 0;
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json:
        stage === 0
          ? {
              ...campaign,
              scenarios: [
                ...campaign.scenarios,
                { revision_id: "rev-old", display_name: "已移除的门户" },
              ],
            }
          : {
              ...detail,
              retired_scenarios: detail.retired_scenarios.map((s) => ({
                ...s,
                cleanup_state: stage === 1 ? "pending" : "complete",
              })),
            },
    }),
  );
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          ...current,
          stage === 0 ? { ...old, active: true, retired: false } : old,
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.getByText("3 / 3", { exact: true })).toBeVisible();
  stage = 1;
  await page.clock.fastForward(16_000);
  await expect(summary.getByText("2 / 2", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "已移除的门户", exact: true }),
  ).toHaveCount(0);
  await page.getByRole("checkbox", { name: "显示已移除环境" }).check();
  await expect(
    page.getByRole("cell", { name: "已移除的门户", exact: true }),
  ).toBeVisible();
  stage = 2;
  const completed = page.waitForResponse(
    (r) => new URL(r.url()).pathname === "/v1/campaigns/l1",
  );
  await page.clock.fastForward(16_000);
  expect(
    (await (await completed).json()).retired_scenarios[0].cleanup_state,
  ).toBe("complete");
  await expect(
    page.getByRole("cell", { name: "已移除的门户", exact: true }),
  ).toBeVisible();
  await expect(summary.getByText("2 / 2", { exact: true })).toBeVisible();
});

test("late assignment responses cannot populate another campaign", async ({
  page,
}) => {
  await setup(page);
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let requested!: () => void;
  const started = new Promise<void>((resolve) => {
    requested = resolve;
  });
  await page.route("**/v1/campaigns/l1/assignments", async (r) => {
    requested();
    await gate;
    await r.fulfill({ json: { assignments: [...current, old] } });
  });
  await page.route("**/v1/campaigns/l2/assignments", (r) =>
    r.fulfill({ json: { assignments: [] } }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  await started;
  await page.getByRole("button", { name: /春季攻防演练.*比赛/ }).click();
  await page.getByRole("menuitem", { name: /夏季演练/ }).click();
  await expect(page).toHaveURL("/match/admin/campaigns/l2/environments");
  await expect(page.getByText("暂无环境", { exact: true })).toBeVisible();
  const received = page.waitForResponse((r) =>
    r.url().endsWith("/v1/campaigns/l1/assignments"),
  );
  release();
  await received;
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      ),
  );
  await expect(page.getByText("暂无环境", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("checkbox", { name: "显示已移除环境" }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toHaveCount(0);
});
