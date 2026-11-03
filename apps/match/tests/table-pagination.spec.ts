import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("filters and sorting reset pagination while shrinking data clamps it", async ({
  page,
}) => {
  await mock(page);
  await page.clock.install();
  let teams = Array.from({ length: 25 }, (_, i) => ({
    id: `team-${i}`,
    name: `队伍${String(i).padStart(2, "0")}`,
  }));
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, teams } }),
  );
  await page.goto("/match/admin/campaigns/l1/participants");
  const next = page.getByRole("button", { name: "下一页", exact: true });
  await next.click();
  await next.click();
  await expect(
    page.getByText("共 25 项 · 第 3 / 3 页", { exact: true }),
  ).toBeVisible();
  await page.getByPlaceholder("筛选队伍名称").fill("队伍00");
  await expect(
    page.getByText("共 1 项 · 第 1 / 1 页", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell").filter({ hasText: "队伍00" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "清除筛选" }).click();
  await next.click();
  await page
    .getByRole("columnheader")
    .getByRole("button", { name: "队伍" })
    .click();
  await expect(
    page.getByText("共 25 项 · 第 1 / 3 页", { exact: true }),
  ).toBeVisible();
  await next.click();
  await next.click();
  teams = teams.slice(0, 2);
  await page.clock.fastForward(16_000);
  await expect(
    page.getByText("共 2 项 · 第 1 / 1 页", { exact: true }),
  ).toBeVisible();
  await expect(next).toBeDisabled();
});
