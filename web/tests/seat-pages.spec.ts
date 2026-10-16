import { test, expect } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { mock, campaign, assignments } from "./fixtures";

test("multiple active red environments remain visible together", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: assignments.map((assignment) => ({
          ...assignment,
          seat_role: "red",
          active: true,
          phase: "ready",
        })),
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges");
  await expect(page.getByRole("link", { name: /继续当前赛题/ })).toHaveCount(2);
});

test("blue seat has an observation page without red actions", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 900 });
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, mode: "offensive", reset_max: 1 } }),
  );
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], seat_role: "blue", generation: 1 }],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/generations", (route) =>
    route.fulfill({
      json: {
        generations: [
          {
            generation: 0,
            started_at: "2026-10-01T00:00:00Z",
            ended_at: "2026-10-02T00:00:00Z",
            topology: "old",
            released: true,
          },
          {
            generation: 1,
            started_at: "2026-10-02T00:00:00Z",
            topology: "current",
            released: false,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/stream**", (route) => {
    const query = new URL(route.request().url()).searchParams;
    expect(
      Number(query.get("end")) - Number(query.get("start")),
    ).toBeLessThanOrEqual(60_000_000_000);
    return route.fulfill({
      json: {
        status: "success",
        data: { resultType: "streams", result: [] },
        pagination: { has_more: false, start: "0", end: "1" },
      },
    });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page).toHaveURL(/\/observations\/a1$/);
  await expect(page.getByRole("heading", { name: "观测工作区" })).toBeVisible();
  await expect(
    page.getByRole("button", { name: /下载 WireGuard/ }),
  ).toHaveCount(0);
  await expect(page.getByText("提交 Flag")).toHaveCount(0);
  await expect(page.getByText("重置请求")).toHaveCount(0);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

test("red seat cannot open blue observation page", async ({ page }) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], seat_role: "red", generation: 0 }],
      },
    }),
  );
  await page.goto("/campaigns/l1/observations/a1");
  await expect(page.getByRole("heading", { name: "观测工作区" })).toHaveCount(
    0,
  );
  await expect(page).toHaveURL(/\/challenges\/a1$/);
});

test("adversarial blue seat can request an approved reset without approval controls", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, mode: "adversarial", reset_max: 1 } }),
  );
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], seat_role: "blue", generation: 1 }],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/generations", (route) =>
    route.fulfill({ json: { generations: [] } }),
  );
  const requests: Array<Record<string, unknown>> = [];
  await page.route("**/v1/assignments/a1/reset", (route) => {
    expect(route.request().headers()["idempotency-key"]).toBeTruthy();
    requests.push({
      id: "reset-blue",
      status: "awaiting_approval",
      reason: route.request().postDataJSON().reason,
      old_generation: 1,
    });
    return route.fulfill({ status: 202, json: requests[0] });
  });
  await page.route("**/v1/assignments/a1/reset-requests", (route) =>
    route.fulfill({ json: { requests } }),
  );
  await page.goto("/campaigns/l1/observations/a1");
  await expect(page.getByRole("heading", { name: "观测工作区" })).toBeVisible();
  await page.getByLabel("重置原因").fill("服务状态异常");
  await page.getByRole("button", { name: "提交重置申请" }).click();
  await expect(page.getByText("待审批", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "批准重置" })).toHaveCount(0);
  await expect(page.getByText("提交 Flag")).toHaveCount(0);
});

test("blue seat selects G0 and downloads a complete checkpointed export", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], seat_role: "blue", generation: 1 }],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/generations", (route) =>
    route.fulfill({
      json: {
        generations: [
          {
            generation: 0,
            started_at: "2026-10-01T00:00:00Z",
            ended_at: "2026-10-02T00:00:00Z",
            topology: "old",
            released: true,
          },
          {
            generation: 1,
            started_at: "2026-10-02T00:00:00Z",
            topology: "current",
            released: false,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/stream**", (route) =>
    route.fulfill({
      json: {
        status: "success",
        data: { resultType: "streams", result: [] },
        pagination: { has_more: false },
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/export**", (route) => {
    const query = new URL(route.request().url()).searchParams;
    expect(query.get("generation")).toBe("0");
    return route.fulfill({
      contentType: "application/x-ndjson",
      body: query.has("cursor")
        ? '{"type":"event","sequence":1,"offset":1,"event":{"process_exec":{}}}\n{"type":"checkpoint","count":1,"complete":true,"snapshot":{"prefix_digest":"test"}}\n'
        : '{"type":"event","sequence":1,"offset":0,"event":{"process_exec":{}}}\n{"type":"checkpoint","count":1,"complete":false,"next_cursor":"next","snapshot":{"prefix_digest":"test"}}\n',
    });
  });
  await page.goto("/campaigns/l1/observations/a1");
  await page.getByRole("button", { name: "G0 · 历史" }).click();
  const download = page.waitForEvent("download");
  await page.getByRole("button", { name: "导出 G0" }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe("cyberfield-a1-g0.ndjson");
  const frames = (await readFile(await file.path(), "utf8"))
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  expect(frames.map((frame) => frame.type)).toEqual([
    "event",
    "checkpoint",
    "event",
    "checkpoint",
  ]);
  expect(frames.at(-1).complete).toBe(true);
});

for (const [view, title] of [
  ["challenges", "没有参赛席位"],
  ["observations", "没有观测席位"],
]) {
  test(`${view} shows a seat explanation for an inaccessible assignment`, async ({
    page,
  }) => {
    await mock(page, "contestant");
    const protectedRequests: string[] = [];
    page.on("request", (request) => {
      const path = new URL(request.url()).pathname;
      if (
        path.startsWith("/v1/assignments/") ||
        path.startsWith("/v1/scenarios/") ||
        path.startsWith("/v1/credentials")
      )
        protectedRequests.push(path);
    });
    await page.goto(`/campaigns/l1/${view}/unassigned`);
    await expect(page.getByText(title, { exact: true })).toBeVisible();
    await expect(page.locator('[data-slot="empty"]')).toBeVisible();
    await expect(page.getByText("页面不存在", { exact: true })).toHaveCount(0);
    expect(protectedRequests).toEqual([]);
  });
}
