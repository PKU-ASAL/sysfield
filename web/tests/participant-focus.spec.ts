import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("offensive teams appear once with their ordered environments", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/match-groups", (route) =>
    route.fulfill({
      json: {
        match_groups: [
          {
            id: "group-a",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "a1",
                scenario_revision_id: "rev-1",
                ordinal: 0,
              },
              {
                assignment_id: "a2",
                scenario_revision_id: "rev-2",
                ordinal: 1,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/participants");
  await expect(
    page.getByRole("heading", { name: "队伍", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "红蓝对局" })).toHaveCount(0);
  await expect(page.getByText("demo-only")).toHaveCount(0);
  await page.getByRole("link", { name: "对局", exact: true }).click();
  await expect(
    page.getByRole("heading", { name: "对局", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Match 总览")).toHaveCount(0);
  await expect(page.getByText("对局列表")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "新建对局" })).toHaveCount(0);
  await page.getByRole("button", { name: /第一队/ }).click();
  await expect(page.getByText("边界门户", { exact: true })).toBeVisible();
  await expect(page.getByText("订单服务", { exact: true })).toBeVisible();
  await page.goto("/admin/campaigns/l1/participants");
  await expect(page.getByRole("region", { name: "参赛准入" })).toBeVisible();
});

test("adversarial pairing requires a blue team and keeps long scenario names inside the viewport", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 900 });
  await mock(page);
  const revision = `sha256:${"a".repeat(64)}`;
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        scenarios: [
          {
            revision_id: revision,
            display_name: "Struts2 S2-045 RCE with a very long scenario name",
          },
        ],
      },
    }),
  );

  await page.goto("/admin/campaigns/l1/matches");
  await expect(
    page.getByRole("heading", { name: "对局", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "新建对局" }).click();
  const selects = page.locator('[data-slot="select-trigger"]');
  await selects.nth(0).click();
  await page.getByRole("option", { name: "第一队" }).click();
  await expect(
    page.getByText("无可选择的蓝队，请先添加另一支队伍"),
  ).toBeVisible();
  await expect(
    page.getByText(/Struts2 S2-045 RCE with a very long/),
  ).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  await expect(page.getByRole("button", { name: "确认创建" })).toBeDisabled();
});

test("adversarial pairing submits its selected scenarios in one request", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        teams: [...campaign.teams, { id: "team-b", name: "第二队" }],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: "新建对局" }).click();
  const selects = page.locator('[data-slot="select-trigger"]');
  await selects.nth(0).click();
  await page.getByRole("option", { name: "第一队" }).click();
  await selects.nth(1).click();
  await page.getByRole("option", { name: "第二队" }).click();
  const request = page.waitForRequest(
    (candidate) =>
      candidate.method() === "POST" &&
      candidate.url().endsWith("/v1/campaigns/l1/match-groups"),
  );
  await page.getByRole("button", { name: "确认创建" }).click();
  expect((await request).postDataJSON()).toEqual({
    red_team_id: "team-a",
    blue_team_id: "team-b",
    revision_ids: ["rev-1", "rev-2"],
  });
});

test("adversarial pairing excludes scenarios already assigned to the red team", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        teams: [...campaign.teams, { id: "team-b", name: "第二队" }],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/match-groups", (route) =>
    route.fulfill({
      json: {
        match_groups: [
          {
            id: "group-a",
            campaign_id: "l1",
            red_team_id: "team-a",
            blue_team_id: "team-b",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "a1",
                scenario_revision_id: "rev-1",
                ordinal: 0,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: "新建对局" }).click();
  await page.locator('[data-slot="select-trigger"]').first().click();
  await page.getByRole("option", { name: "第一队" }).click();
  await expect(page.getByRole("checkbox", { name: /边界门户/ })).toBeDisabled();
  await expect(page.getByRole("checkbox", { name: /订单服务/ })).toBeChecked();
});

test("offensive observer binding is Match-scoped", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        mode: "offensive",
        teams: [...campaign.teams, { id: "team-b", name: "第二队" }],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/match-groups", (route) =>
    route.fulfill({
      json: {
        match_groups: [
          {
            id: "group-a",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "a1",
                scenario_revision_id: "rev-1",
                ordinal: 0,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /第一队/ }).click();
  await page.getByRole("button", { name: "配置蓝队" }).click();
  await page.locator('[data-slot="select-trigger"]').click();
  await page.getByRole("option", { name: "第二队" }).click();
  const request = page.waitForRequest(
    (candidate) =>
      candidate.method() === "POST" &&
      candidate.url().endsWith("/match-groups/group-a/observer"),
  );
  await page.getByRole("button", { name: "保存" }).click();
  expect((await request).postDataJSON()).toEqual({ blue_team_id: "team-b" });
});

test("existing empty offensive Match can initialize its scenario environments", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, mode: "offensive" } }),
  );
  await page.route("**/v1/campaigns/l1/match-groups", (route) =>
    route.fulfill({
      json: {
        match_groups: [
          {
            id: "group-a",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 1,
            environments: [],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /第一队/ }).click();
  const request = page.waitForRequest(
    (candidate) =>
      candidate.method() === "POST" &&
      candidate.url().endsWith("/match-groups/group-a/initialize"),
  );
  await page.getByRole("button", { name: "生成赛题环境" }).click();
  await request;
});

test("Match environment status failure is not reported as missing", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/match-groups", (route) =>
    route.fulfill({
      json: {
        match_groups: [
          {
            id: "group-a",
            campaign_id: "l1",
            red_team_id: "team-a",
            max_active_environments: 1,
            environments: [
              {
                assignment_id: "a1",
                scenario_revision_id: "rev-1",
                ordinal: 0,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/assignments", (route) =>
    route.fulfill({ status: 503, json: { error: "unavailable" } }),
  );
  await page.goto("/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /第一队/ }).click();
  await expect(page.getByText("状态不可用")).toBeVisible();
  await expect(page.getByText("环境状态加载失败")).toBeVisible();
  await expect(page.getByText("未创建")).toHaveCount(0);
});

test("empty offensive environment links to its Match recovery step", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/assignments", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        assignments: [],
        ready_count: 0,
        failed_count: 0,
      },
    }),
  );
  await page.goto("/admin/campaigns/l1");
  await expect(page.getByRole("link", { name: "查看对局" })).toHaveAttribute(
    "href",
    "/admin/campaigns/l1/matches",
  );
  await page.goto("/admin/campaigns/l1/environments");
  await expect(page.getByRole("link", { name: "查看对局" })).toHaveAttribute(
    "href",
    "/admin/campaigns/l1/matches",
  );
});
