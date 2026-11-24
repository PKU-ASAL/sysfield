import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("admin deep links survive reload and browser history", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants");
  await expect(
    page.getByRole("heading", { name: "队伍", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("第一队", { exact: true })).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "队伍", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "赛题与环境" }).click();
  await page.getByRole("link", { name: "环境", exact: true }).click();
  await expect(page).toHaveURL(/\/environments$/);
  await page.goBack();
  await expect(
    page.getByRole("heading", { name: "队伍", exact: true }),
  ).toBeVisible();
});

test("overview contains summary rather than import and whole environment table", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1");
  await expect(
    page.getByRole("heading", { name: "比赛概览", exact: true }),
  ).toBeVisible();
  await expect(page.locator("textarea")).toHaveCount(0);
  await expect(
    page.getByRole("columnheader", { name: "assignment_id" }),
  ).toHaveCount(0);
});

test("mismatched contestant identity never renders another campaign", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.goto("/campaigns/l2/challenges");
  await expect(
    page.getByText("春季攻防演练", {
      exact: true,
    }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: /继续当前赛题/ })).toHaveCount(0);
});

test("unknown routes show a recovery path", async ({ page }) => {
  await mock(page);
  await page.goto("/admin/does-not-exist");
  await expect(page.getByText("找不到这个页面", { exact: true })).toBeVisible();
});

for (const width of [375, 768, 1440]) {
  test(`contestant layout fits ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await mock(page, "contestant");
    await page.goto("/campaigns/l1/challenges/a1");
    await expect(
      page.getByRole("button", { name: "下载 WireGuard 配置" }),
    ).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  });
}

for (const width of [375, 1440]) {
  test(`campaign switcher opens and switches without crashing at ${width}px`, async ({
    page,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.setViewportSize({ width, height: 900 });
    await mock(page);
    await page.goto("/admin/campaigns/l1/participants");
    if (width < 768)
      await page
        .locator('[data-slot="sidebar-inset"]')
        .getByRole("button", { name: "Toggle Sidebar" })
        .click();
    await expect(page.getByText("管理控制台", { exact: true })).toHaveCount(0);
    await page.getByRole("button", { name: /春季攻防演练.*比赛/ }).click();
    await expect(
      page.getByRole("menuitem", { name: /夏季演练/ }),
    ).toBeVisible();
    await page.getByRole("menuitem", { name: /夏季演练/ }).click();
    await expect(page).toHaveURL("/admin/campaigns/l2/participants");
    await expect(
      page.getByRole("heading", { name: "队伍", exact: true }),
    ).toBeVisible();
    if (width < 768)
      await page
        .locator('[data-slot="sidebar-inset"]')
        .getByRole("button", { name: "Toggle Sidebar" })
        .click();
    await page.getByRole("link", { name: "返回整体管理", exact: true }).click();
    await expect(page).toHaveURL("/admin");
    if (width < 768)
      await page
        .locator('[data-slot="sidebar-inset"]')
        .getByRole("button", { name: "Toggle Sidebar" })
        .click();
    await expect(page.getByText("管理控制台", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("link", { name: "返回整体管理", exact: true }),
    ).toHaveCount(0);
    expect(errors).toEqual([]);
  });
}

test("switcher supports keyboard selection and escape restores focus", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants");
  const trigger = page.getByRole("button", { name: /春季攻防演练.*比赛/ });
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("menu")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await page.keyboard.press("Enter");
  await page.getByRole("menuitem", { name: /夏季演练/ }).focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/admin/campaigns/l2/participants");
});

test("contestant dashboards use contestant credentials and endpoints", async ({
  page,
}) => {
  await mock(page, "contestant");
  const wrongRequests: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (
      [
        "/v1/scoreboard",
        "/v1/scoreboard/history",
        "/v1/sla",
        "/v1/campaigns",
      ].includes(path)
    )
      wrongRequests.push(path);
  });
  await page.route("**/v1/contestant/scoreboard/snapshot", (route) =>
    route.fulfill({
      json: {
        snapshot_at: "2026-11-15T00:00:00Z",
        campaign_id: "l1",
        standings: [
          {
            name: "第一队",
            team_name: "第一队",
            team_id: "team-a",
            campaign_id: "l1",
            pos: 1,
            score: 10,
            members: [],
          },
        ],
        series: [
          {
            name: "第一队",
            team_name: "第一队",
            team_id: "team-a",
            campaign_id: "l1",
            points: [{ t: 1700000000, score: 10 }],
          },
        ],
      },
    }),
  );
  await page.goto("/campaigns/l1/scoreboard");
  await expect(page.locator('[data-slot="chart"]')).toBeVisible();
  await expect(page.getByRole("row", { name: /第一队/ })).toBeVisible();
  await page.getByRole("link", { name: "服务状态", exact: true }).click();
  await expect(
    page.getByText("该比赛暂无环境或 SLA 数据", { exact: true }),
  ).toBeVisible();
  expect(wrongRequests).toEqual([]);
});

test("contestant A board has the same layout as the admin one: trend first, then a filterable ranking", async ({
  page,
}) => {
  await mock(page, "contestant");
  const entry = (n: number, name: string) => ({
    name,
    team_name: name,
    team_id: `team-${n}`,
    campaign_id: "l1",
    pos: n,
    score: 100 - n,
    members: [],
  });
  await page.route("**/v1/contestant/scoreboard/snapshot", (route) =>
    route.fulfill({
      json: {
        snapshot_at: "2026-11-15T00:00:00Z",
        campaign_id: "l1",
        standings: [entry(1, "第一队"), entry(2, "第二队")],
        series: [1, 2].map((n) => ({
          ...entry(n, `第${n}队`),
          points: [{ t: 1700000000, score: 10 * n }],
        })),
      },
    }),
  );
  await page.goto("/campaigns/l1/scoreboard");
  await expect(
    page
      .getByRole("tabpanel", { name: "A 榜" })
      .locator('[data-slot="card-title"]'),
  ).toHaveText(["得分趋势", "A 榜 · Flag 成绩"]);
  // The plot keeps its token height however many teams the legend lists.
  const plot = await page.locator('[data-slot="chart"]').boundingBox();
  expect(plot!.height).toBeGreaterThanOrEqual(250);
  await page.getByRole("searchbox", { name: "筛选排名队伍" }).fill("第二");
  await expect(page.getByRole("row", { name: /第一队/ })).toHaveCount(0);
  await page
    .getByRole("row", { name: /第二队/ })
    .getByRole("button")
    .click();
  await expect(page.getByText("已选 第二队")).toBeVisible();
  // The progress link points at an admin page: contestants never get it.
  await expect(page.getByRole("link", { name: "查看该队进度" })).toHaveCount(0);
});
