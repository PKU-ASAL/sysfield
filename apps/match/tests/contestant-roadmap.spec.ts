import { test, expect, type Page } from "@playwright/test";
import { mock, campaign, assignments } from "./fixtures";

const open = {
  mode: "auto",
  available: true,
  reason: "auto",
  missing_prerequisite_revision_ids: [],
  closing: false,
};
const scenarios = [
  {
    revision_id: "root",
    display_name: "入口服务",
    release: { mode: "auto", prerequisite_revision_ids: [] },
  },
  {
    revision_id: "wiki",
    display_name: "企业知识库",
    release: { mode: "auto", prerequisite_revision_ids: ["root"] },
  },
  {
    revision_id: "backup",
    display_name: "备份服务",
    release: { mode: "auto", prerequisite_revision_ids: ["root"] },
  },
  {
    revision_id: "core",
    display_name: "核心数据",
    release: { mode: "auto", prerequisite_revision_ids: ["wiki", "backup"] },
  },
];
const roster = scenarios.map((scenario, index) => ({
  ...assignments[0],
  assignment_id: scenario.revision_id,
  scenario_revision_id: scenario.revision_id,
  display_name: scenario.display_name,
  match_id: "match-one",
  active: index === 1,
  release:
    index === 3
      ? {
          ...open,
          available: false,
          reason: "prerequisites_unsolved",
          missing_prerequisite_revision_ids: ["wiki", "backup"],
        }
      : open,
}));

async function setup(page: Page) {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, scenarios } }),
  );
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: roster,
      },
    }),
  );
  await page.route("**/v1/contestant/assignments/*/progress", (route) => {
    const solved = route.request().url().includes("/root/") ? 2 : 0;
    return route.fulfill({
      json: {
        solved,
        score: solved * 50,
        items: [1, 2].map((number) => ({
          number,
          solved: solved === 2,
          score: solved ? 50 : 0,
        })),
      },
    });
  });
}

test("runtime restrictions preserve read-only observation navigation", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          {
            ...roster[0],
            seat_role: "blue",
            admin_paused: true,
            suspend_pending: true,
            release: { ...open, closing: true },
          },
        ],
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(detail.getByText("管理员已暂停此环境")).toBeVisible();
  await expect(detail.getByRole("link", { name: "查看观测" })).toHaveAttribute(
    "href",
    "/campaigns/l1/observations/root",
  );
});

test("arrow keys move to the adjacent node in a straight chain", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        scenarios: scenarios.map((scenario, index) => ({
          ...scenario,
          release: {
            mode: "auto",
            prerequisite_revision_ids: index
              ? [scenarios[index - 1].revision_id]
              : [],
          },
        })),
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  const graph = page.getByRole("region", { name: "赛题路线图" });
  await graph.locator('[data-task="core"]').click();
  await graph.locator('[data-task="core"]').press("ArrowLeft");
  await expect(graph.locator('[data-task="backup"]')).toBeFocused();
});

test("missing Match identity never claims complete relationship evidence", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...roster[0], match_id: undefined }],
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  await expect(page.getByText(/部分前置关系不可用/)).toBeVisible();
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(detail.getByText("关系待确认", { exact: true })).toHaveCount(2);
  await expect(detail.getByText("无前置要求", { exact: true })).toHaveCount(0);
});

test("roadmap uses real prerequisites, highlights ancestry and keeps selection read-only", async ({
  page,
}) => {
  await setup(page);
  const writes: string[] = [];
  page.on("request", (request) => {
    if (request.method() !== "GET") writes.push(request.url());
  });
  await page.goto("/campaigns/l1/challenges");
  const graph = page.getByRole("region", { name: "赛题路线图" });
  await expect(graph).toBeVisible();
  await expect(graph.locator("[data-edge]")).toHaveCount(4);
  await graph.locator('[data-task="core"]').click();
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(detail.getByRole("heading", { name: "核心数据" })).toBeVisible();
  await expect(detail.getByText("需要全部完成", { exact: true })).toBeVisible();
  await expect(
    detail.getByRole("button", { name: /企业知识库/ }),
  ).toBeVisible();
  await expect(detail.getByRole("button", { name: /备份服务/ })).toBeVisible();
  await expect(
    detail.getByRole("button", { name: "完成前置后解锁" }),
  ).toBeDisabled();
  await expect(
    graph.getByRole("button", { name: "入口服务", exact: true }),
  ).toContainText("已完成");
  expect(writes).toEqual([]);
  await graph.locator('[data-task="core"]').press("Home");
  await expect(graph.locator('[data-task="root"]')).toBeFocused();
  await graph.locator('[data-task="root"]').press("End");
  await expect(graph.locator('[data-task="core"]')).toBeFocused();
  await page.getByRole("button", { name: "卡片", exact: true }).click();
  await expect(graph).toHaveCount(0);
  await expect(
    page.getByRole("link", { name: "查看赛题", exact: true }),
  ).toHaveCount(4);
});

test("polling shows server overrides instead of deriving availability from progress", async ({
  page,
}) => {
  await setup(page);
  await page.clock.install();
  let mode = "force_closed";
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: roster.map((row) =>
          row.assignment_id === "core"
            ? {
                ...row,
                release: {
                  ...open,
                  mode,
                  available: mode === "force_open",
                  reason: mode,
                },
              }
            : row,
        ),
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  await page
    .getByRole("region", { name: "赛题路线图" })
    .locator('[data-task="core"]')
    .click();
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(detail.getByText("管理员已统一关闭此赛题")).toBeVisible();
  mode = "force_open";
  await page.clock.fastForward(16000);
  await expect(
    detail.getByRole("link", { name: "查看赛题", exact: true }),
  ).toBeVisible();
  await expect(
    detail.getByText("管理员统一开放，当前不受前置条件限制。"),
  ).toBeVisible();
});

test("matches and blue seats stay isolated and mobile graph does not widen page", async ({
  page,
}) => {
  await setup(page);
  const progressReads: string[] = [];
  page.on("request", (request) => {
    if (request.url().endsWith("/progress")) progressReads.push(request.url());
  });
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          ...roster,
          ...roster.map((row) => ({
            ...row,
            assignment_id: `blue-${row.assignment_id}`,
            match_id: "match-two",
            red_team_name: "第二队",
            seat_role: "blue",
            release: open,
          })),
        ],
      },
    }),
  );
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/campaigns/l1/challenges");
  await page.getByRole("combobox", { name: "选择对局" }).click();
  await page.getByRole("option", { name: /match-two/ }).click();
  const graph = page.getByRole("region", { name: "赛题路线图" });
  await expect(graph.locator("[data-edge]")).toHaveCount(4);
  await graph.locator('[data-task="blue-core"]').click();
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(
    detail.getByRole("link", { name: "查看观测", exact: true }),
  ).toHaveAttribute("href", "/campaigns/l1/observations/blue-core");
  expect(progressReads.some((url) => url.includes("blue-"))).toBe(false);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});

test("progress failure and missing graph metadata remain unknown", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/contestant/assignments/*/progress", (route) =>
    route.fulfill({ status: 503, json: { error: "progress unavailable" } }),
  );
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        scenarios: scenarios.filter((row) => row.revision_id !== "backup"),
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  const graph = page.getByRole("region", { name: "赛题路线图" });
  await graph.locator('[data-task="core"]').click();
  const detail = page.getByRole("complementary", { name: "赛题详情" });
  await expect(detail.getByText("进度读取失败")).toBeVisible();
  await expect(detail.getByRole("button", { name: "重试进度" })).toBeVisible();
  await expect(
    detail.getByRole("button", { name: /企业知识库/ }),
  ).toBeVisible();
  await expect(detail.getByRole("button", { name: /备份服务/ })).toBeVisible();
  await expect(graph.locator('[data-task="root"]')).not.toContainText("已完成");
  await expect(page.getByText(/部分前置关系不可用/)).toBeVisible();
});

test("cyclic rules render a warning without misleading edges", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        scenarios: scenarios.map((scenario) =>
          scenario.revision_id === "root"
            ? {
                ...scenario,
                release: { mode: "auto", prerequisite_revision_ids: ["core"] },
              }
            : scenario,
        ),
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  await expect(page.getByText("前置关系无效，暂不展示连线。")).toBeVisible();
  await expect(page.locator("[data-edge]")).toHaveCount(0);
  await expect(page.locator("[data-task]")).toHaveCount(4);
});

test("missing predecessors never connect to another Match or expose unassigned names", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          roster[3],
          ...roster
            .slice(0, 3)
            .map((row) => ({ ...row, match_id: "other-match" })),
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        scenarios: [
          ...scenarios,
          {
            revision_id: "not-assigned",
            display_name: "不可见的其他赛题",
            release: { mode: "auto", prerequisite_revision_ids: [] },
          },
        ],
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  await expect(page.locator("[data-task]")).toHaveCount(1);
  await expect(page.locator("[data-edge]")).toHaveCount(0);
  await expect(
    page.getByText("2 项前置关系无法在当前对局中确认。"),
  ).toBeVisible();
  await expect(page.getByText("不可见的其他赛题")).toHaveCount(0);
});

test("a stale progress response cannot cross an Assignment generation change", async ({
  page,
}) => {
  await setup(page);
  await page.clock.install();
  let generation = 0;
  let started = false;
  let finish!: () => void;
  const gate = new Promise<void>((resolve) => {
    finish = resolve;
  });
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...roster[0], generation }],
      },
    }),
  );
  await page.route(
    "**/v1/contestant/assignments/root/progress",
    async (route) => {
      const originalGeneration = generation;
      if (originalGeneration === 0) {
        started = true;
        await gate;
      }
      await route.fulfill({
        json: {
          solved: originalGeneration === 0 ? 1 : 0,
          score: 0,
          items: [{ number: 1, solved: originalGeneration === 0, score: 0 }],
        },
      });
    },
  );
  await page.goto("/campaigns/l1/challenges");
  await expect.poll(() => started).toBe(true);
  generation = 1;
  await page.clock.fastForward(16000);
  const node = page.locator('[data-task="root"]');
  await expect(node).toContainText("计分点 0 / 1");
  const response = page.waitForResponse((response) =>
    response.url().endsWith("/root/progress"),
  );
  finish();
  await response;
  await expect(node).toContainText("计分点 0 / 1");
  await expect(node).not.toContainText("已完成");
});
