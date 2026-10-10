import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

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
  await page.getByRole("link", { name: "准入信息" }).click();
  await expect(page).toHaveURL(/\/access$/);
  await expect(page.getByRole("heading", { name: "准入信息" })).toBeVisible();
});
