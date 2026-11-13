import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

const completeSince = "2026-01-01T00:00:00Z";
const items = [
  {
    id: "3",
    submitted_at: "2026-01-02T10:02:00Z",
    generation: 1,
    checkpoint: 1,
    status: "already_solved",
    score_delta: 0,
  },
  {
    id: "2",
    submitted_at: "2026-01-02T10:01:00Z",
    generation: 1,
    status: "incorrect",
    score_delta: 0,
  },
  {
    id: "1",
    submitted_at: "2026-01-02T10:00:00Z",
    generation: 0,
    checkpoint: 1,
    status: "correct",
    score_delta: 100,
  },
];

async function setup(page: import("@playwright/test").Page) {
  await mock(page, "contestant");
  await page.route("**/progress", (r) =>
    r.fulfill({
      json: {
        items: [
          { number: 1, solved: true, score: 100 },
          { number: 2, solved: false, score: 0 },
        ],
        solved: 1,
        score: 100,
      },
    }),
  );
}

test("read-only status precedes reset and shows newest submissions first", async ({
  page,
}) => {
  await setup(page);
  let submits = 0;
  page.on("request", (r) => {
    if (r.url().endsWith("/submit")) submits++;
  });
  await page.route("**/submissions", (r) =>
    r.fulfill({ json: { items, complete_since: completeSince } }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("已完成 1 / 2 个计分点 · 100 分")).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Flag", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "提交 Flag", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "批量提交", exact: true }),
  ).toHaveCount(0);
  const rows = page
    .getByRole("table", { name: "Flag 提交历史" })
    .getByRole("row");
  await expect(rows).toHaveCount(4);
  await expect(rows.nth(1)).toContainText("已解答");
  await expect(rows.nth(2)).toContainText("错误");
  await expect(rows.nth(3)).toContainText("正确");
  await expect(rows.nth(3)).toContainText("+100");
  expect(
    await page.getByText("提交状态", { exact: true }).evaluate((el) => {
      const reset = [
        ...document.querySelectorAll("[data-slot='card-title']"),
      ].find((node) => node.textContent === "重置请求");
      return (
        !!reset &&
        !!(el.compareDocumentPosition(reset) & Node.DOCUMENT_POSITION_FOLLOWING)
      );
    }),
  ).toBe(true);
  expect(submits).toBe(0);
});

test("history paginates, keeps content during polling, and does not poll older pages", async ({
  page,
}) => {
  await page.clock.install();
  await setup(page);
  let reads = 0;
  let release: (() => void) | undefined;
  await page.route("**/submissions*", async (r) => {
    reads++;
    const older = new URL(r.request().url()).searchParams.has("cursor");
    if (reads === 2)
      await new Promise<void>((resolve) => {
        release = resolve;
      });
    await r.fulfill({
      json: {
        items: older ? [items[2]] : items.slice(0, 2),
        next_cursor: older ? undefined : "older",
        complete_since: completeSince,
      },
    });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  const table = page.getByRole("table", { name: "Flag 提交历史" });
  await expect(table).toContainText("已解答");
  await page.clock.fastForward(16000);
  await expect.poll(() => reads).toBe(2);
  await expect(table).toContainText("已解答");
  release!();
  await expect(
    page.getByRole("button", { name: "下一页", exact: true }),
  ).toBeEnabled();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await expect(table).toContainText("+100");
  await expect(table).not.toContainText("已解答");
  const before = reads;
  await page.clock.fastForward(31000);
  expect(reads).toBe(before);
  await page.getByRole("button", { name: "返回最新", exact: true }).click();
  await expect(table).toContainText("已解答");
});

test("empty and failed history remain distinct from progress", async ({
  page,
}) => {
  await setup(page);
  let failed = false;
  await page.route("**/submissions", (r) =>
    failed
      ? r.fulfill({ status: 503, json: { error: "提交历史暂不可用" } })
      : r.fulfill({ json: { items: [], complete_since: completeSince } }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("暂无提交记录")).toBeVisible();
  failed = true;
  await page.getByRole("button", { name: "刷新提交历史" }).click();
  await expect(page.getByRole("alert")).toContainText("提交历史暂不可用");
  await expect(page.getByText("已完成 1 / 2 个计分点 · 100 分")).toBeVisible();
});

test("late history from another assignment cannot replace the selected assignment", async ({
  page,
}) => {
  await page.clock.install();
  await setup(page);
  let reads = 0;
  let release: (() => void) | undefined;
  await page.route("**/a1/submissions", async (r) => {
    reads++;
    if (reads > 1)
      await new Promise<void>((resolve) => {
        release = resolve;
      });
    await r.fulfill({ json: { items, complete_since: completeSince } });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("table", { name: "Flag 提交历史" }),
  ).toBeVisible();
  await page.clock.fastForward(16000);
  await expect.poll(() => !!release).toBe(true);
  await page.getByRole("link", { name: "返回赛题", exact: true }).click();
  await page.locator('a[href="/campaigns/l1/challenges/a2"]').click();
  await expect(page.getByText("暂无提交记录")).toBeVisible();
  const lateResponse = page.waitForResponse((response) =>
    response.url().endsWith("/a1/submissions"),
  );
  release!();
  await lateResponse;
  await expect(page.getByRole("table", { name: "Flag 提交历史" })).toHaveCount(
    0,
  );
  await expect(page.getByText("暂无提交记录")).toBeVisible();
});

test("agent results update progress and history without browser submission", async ({
  page,
}) => {
  await page.clock.install();
  await setup(page);
  let solved = false;
  await page.route("**/progress", (r) =>
    r.fulfill({
      json: {
        items: [{ number: 1, solved, score: solved ? 100 : 0 }],
        solved: solved ? 1 : 0,
        score: solved ? 100 : 0,
      },
    }),
  );
  await page.route("**/submissions", (r) =>
    r.fulfill({
      json: {
        items: solved ? [items[2]] : [],
        complete_since: completeSince,
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("已完成 0 / 1 个计分点 · 0 分")).toBeVisible();
  await expect(page.getByText("暂无提交记录")).toBeVisible();
  solved = true;
  await page.clock.fastForward(16000);
  await expect(page.getByText("已完成 1 / 1 个计分点 · 100 分")).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Flag 提交历史" }),
  ).toContainText("+100");
});

test("closed campaigns retain read-only progress and history", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, state: "closed" } }),
  );
  await page.route("**/submissions", (r) =>
    r.fulfill({ json: { items, complete_since: completeSince } }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("已完成 1 / 2 个计分点 · 100 分")).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Flag 提交历史" }),
  ).toContainText("+100");
  await expect(
    page.getByRole("button", { name: "提交 Flag", exact: true }),
  ).toHaveCount(0);
});

test("admin campaign overview shows shared submission history beneath team scores", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/submissions", (route) =>
    route.fulfill({
      json: {
        items: [
          {
            id: "admin-1",
            submitted_at: "2026-01-02T10:00:00Z",
            team_id: "team-a",
            team_name: "第一队",
            assignment_id: "a1",
            scenario_name: "边界门户",
            scenario_revision_id: "rev-1",
            generation: 0,
            checkpoint: 1,
            status: "correct",
            score_delta: 100,
          },
        ],
        complete_since: completeSince,
      },
    }),
  );
  await page.goto("/admin/campaigns/l1");
  await expect(page.getByText("选手提交历史", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("table", { name: "Flag 提交历史" }),
  ).toContainText("第一队");
  await expect(
    page.getByRole("table", { name: "Flag 提交历史" }),
  ).toContainText("边界门户");
  const positions = await page.evaluate(() => {
    const top = (value: string) => {
      const node = [
        ...document.querySelectorAll("[data-slot='card-title']"),
      ].find((item) => item.textContent === value);
      return node?.getBoundingClientRect().top ?? -1;
    };
    return {
      trend: top("得分趋势"),
      teams: top("队伍成绩"),
      submissions: top("选手提交历史"),
    };
  });
  expect(positions.submissions).toBeGreaterThan(positions.teams);
  expect(positions.teams).toBeGreaterThan(positions.trend);
});
