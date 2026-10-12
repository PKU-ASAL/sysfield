import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("team roster keeps access and match setup on separate pages", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/matches", (route) =>
    route.fulfill({
      json: {
        matches: [
          {
            id: "match-a1",
            campaign_id: "l1",
            assignment_id: "a1",
            finalized: true,
            seats: [{ id: "red", team_id: "team-a", role: "red" }],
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
  await expect(page.getByText("边界门户", { exact: true })).toBeVisible();
  await expect(page.getByText("选择赛题", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "新建对局" }).click();
  await expect(page.getByText("选择赛题", { exact: true })).toBeVisible();
  await page.goto("/admin/campaigns/l1/participants");
  await expect(page.getByRole("region", { name: "参赛准入" })).toBeVisible();
});

test("single-team match setup explains the missing blue team and keeps revision text inside its field", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 900 });
  await mock(page);
  const revision = `sha256:${"a".repeat(64)}`;
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        mode: "offensive",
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
  await page.getByRole("button", { name: "新建对局" }).click();
  const selects = page.locator('[data-slot="select-trigger"]');
  await selects.nth(0).click();
  await page.getByRole("option", { name: /Struts2 S2-045 RCE/ }).click();
  await expect(selects.nth(0)).toContainText("sha256:aaaaaaaa…");
  await selects.nth(1).click();
  await page.getByRole("option", { name: "第一队" }).click();
  await expect(page.getByText("无可选择的蓝队，可留空")).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
  const request = page.waitForRequest(
    (candidate) =>
      candidate.method() === "POST" &&
      candidate.url().endsWith("/v1/campaigns/l1/matches"),
  );
  await page.getByRole("button", { name: "确认创建" }).click();
  expect((await request).postDataJSON()).toEqual({
    revision_id: revision,
    red_team_id: "team-a",
  });
});

test("empty environment and overview link to the next setup step", async ({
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
  await expect(page.getByRole("link", { name: "新建对局" })).toHaveAttribute(
    "href",
    "/admin/campaigns/l1/matches",
  );
  await page.goto("/admin/campaigns/l1/environments");
  await expect(page.getByRole("link", { name: "新建对局" })).toHaveAttribute(
    "href",
    "/admin/campaigns/l1/matches",
  );
});
