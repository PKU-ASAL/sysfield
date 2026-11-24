import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("B leaderboard shows projected score and pending applied version separately", async ({
  page,
}) => {
  await mock(page, "admin");
  await page.route("**/b-score/snapshot*", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        enabled: true,
        snapshot_at: "2026-11-16T00:00:00Z",
        standings: [
          {
            team_id: "red",
            team_name: "红队 Alpha",
            base_score: 100,
            score: 90,
            pos: 1,
          },
        ],
        targets: [
          {
            assignment_id: "a",
            scenario_revision_id: "sha256:r",
            generation: 1,
            team_id: "red",
            team_name: "红队 Alpha",
            match_id: "match-1",
            display_name: "L3 环境",
            deduction_basis_points: 2000,
            applied_basis_points: 1000,
            accepted_version: 2,
            applied_version: 1,
            status: "pending",
            awards: [
              {
                award_id: 1,
                objective_key: "flag-1",
                base_score: 100,
                net_score: 90,
              },
            ],
            objective_adjustments: [
              {
                objective_key: "flag-1",
                deduction_basis_points: 2000,
                applied_basis_points: 1000,
                accepted_version: 2,
                applied_version: 1,
                use_environment_default: false,
                status: "pending",
              },
            ],
          },
        ],
      },
    }),
  );
  const snapshotRequest = page.waitForRequest((request) => {
    const url = new URL(request.url());
    return (
      url.pathname === "/v1/b-score/snapshot" &&
      url.searchParams.get("campaign_id") === "l1" &&
      url.searchParams.get("limit") === "50"
    );
  });
  await page.goto("/admin/campaigns/l1");
  await page.getByRole("tab", { name: "B 榜", exact: true }).click();
  await snapshotRequest;
  await expect(
    page.getByRole("heading", { name: "B 榜 · 扣减后成绩" }),
  ).toBeVisible();
  await expect(
    page.getByText("已应用 10% · 已接收 20%", { exact: true }),
  ).not.toBeVisible();
  await page.locator("summary").filter({ hasText: "L3 环境" }).click();
  await expect(
    page.getByText("已应用 10% · 已接收 20%", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("等待更新", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      /计分点独立扣减：flag-1 · 已应用 10% \/ 已接收 20%（等待更新）/,
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "90", exact: true }).first(),
  ).toBeVisible();
});

test("contestant B tab renders scores only even when the response includes details", async ({
  page,
}) => {
  await mock(page, "contestant");
  let calls = 0;
  await page.route("**/b-score/snapshot*", (route) => {
    const url = new URL(route.request().url());
    expect(url.pathname).toBe("/v1/contestant/b-score/snapshot");
    expect(url.searchParams.has("campaign_id")).toBe(false);
    calls++;
    return route.fulfill({
      json: {
        enabled: true,
        snapshot_at: "2026-11-16T00:00:00Z",
        config: {
          publisher: "private-publisher",
          accept_until: "2026-12-01T00:00:00Z",
        },
        standings: [
          {
            team_id: "red",
            team_name: "分数队伍",
            base_score: 100,
            score: 83,
            pos: 1,
          },
        ],
        targets: [
          {
            assignment_id: "private-assignment",
            match_id: "private-match",
            display_name: "private-scenario",
            team_name: "分数队伍",
            generation: 3,
            status: "pending",
            awards: [],
            objective_adjustments: [],
          },
        ],
        next: "private-cursor",
      },
    });
  });
  await page.goto("/campaigns/l1/scoreboard");
  await expect(
    page.getByRole("tab", { name: "A 榜", exact: true }),
  ).toHaveAttribute("aria-selected", "true");
  expect(calls).toBe(0);
  await page.getByRole("tab", { name: "B 榜", exact: true }).click();
  await expect(
    page.getByRole("cell", { name: "83", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("columnheader")).toHaveText([
    "排名",
    "队伍",
    "分数",
  ]);
  for (const text of [
    "private-publisher",
    "private-assignment",
    "private-match",
    "private-scenario",
    "已处理原分",
    "扣减",
    "指令版本",
    "服务配置",
  ]) {
    await expect(page.getByText(text, { exact: false })).toHaveCount(0);
  }
  await expect(
    page.getByRole("navigation", { name: "环境明细分页" }),
  ).toHaveCount(0);
});

test("admin can page environment details backwards and edit existing configuration", async ({
  page,
}) => {
  await mock(page, "admin");
  const cursors: string[] = [];
  const saved: unknown[] = [];
  await page.route("**/b-score/snapshot*", (route) => {
    const url = new URL(route.request().url());
    const after = url.searchParams.get("after") ?? "";
    cursors.push(after);
    return route.fulfill({
      json: {
        enabled: true,
        snapshot_at: "2026-11-16T00:00:00Z",
        config: {
          publisher: "detector-one",
          accept_until: "2026-12-01T10:30:45Z",
        },
        standings: [],
        targets: [],
        next: after ? undefined : "page-two",
      },
    });
  });
  await page.route("**/b-score/config", async (route) => {
    saved.push(route.request().postDataJSON());
    await route.fulfill({ status: 204 });
  });
  await page.goto("/admin/campaigns/l1/scoreboard");
  await page.getByRole("tab", { name: "B 榜", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "上一页", exact: true }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await expect(page.getByText("环境明细 · 第 2 页")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "下一页", exact: true }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "上一页", exact: true }).click();
  await expect(page.getByText("环境明细 · 第 1 页")).toBeVisible();
  expect(cursors.slice(0, 3)).toEqual(["", "page-two", ""]);
  await page.getByRole("button", { name: "编辑 B 榜配置" }).click();
  const dialog = page.getByRole("dialog", { name: "B 榜服务配置" });
  await expect(dialog.getByLabel("发布服务身份")).toHaveValue("detector-one");
  await expect(dialog.getByLabel("接收截止时间")).not.toHaveValue("");
  await expect(dialog.getByRole("button", { name: "保存配置" })).toBeDisabled();
  await dialog.getByLabel("发布服务身份").fill("detector-two");
  await dialog.getByRole("button", { name: "保存配置" }).click();
  await expect(dialog).not.toBeVisible();
  expect(saved).toEqual([
    { publisher: "detector-two", accept_until: "2026-12-01T10:30:45Z" },
  ]);
});
