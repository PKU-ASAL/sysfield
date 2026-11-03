import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("admin sidebar groups related pages without a breadcrumb bar", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  await expect(page.getByRole("navigation", { name: "面包屑" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "赛题与环境" })).toBeVisible();
  await expect(page.getByRole("button", { name: "队伍与对局" })).toBeVisible();
  await expect(page.getByRole("link", { name: "准入信息" })).toHaveCount(0);
  await page.getByRole("button", { name: "赛题与环境" }).click();
  await expect(page.getByRole("link", { name: "日志分析" })).toBeVisible();
  await page.getByRole("button", { name: "队伍与对局" }).click();
  await expect(
    page.getByRole("link", { name: "对局", exact: true }),
  ).toBeHidden();
  await page.getByRole("button", { name: "队伍与对局" }).click();
  await expect(
    page.getByRole("link", { name: "对局", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "Toggle Sidebar" }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "切换到浅色" })).toBeVisible();
});

test("team additions share one command entry", async ({ page }) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  await expect(page.getByRole("link", { name: "批量导入" })).toHaveCount(0);
  await page.getByRole("button", { name: "添加队伍" }).click();
  await expect(page.getByRole("menuitem", { name: "新建队伍" })).toBeVisible();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await expect(page).toHaveURL(/\/participants$/);
  await expect(
    page.getByRole("dialog", { name: "批量导入队伍" }),
  ).toBeVisible();
});

test("collapsed sidebar keeps group navigation available", async ({ page }) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "Toggle Sidebar" }).click();
  await expect(
    page.locator('[data-slot="sidebar"][data-state="collapsed"]'),
  ).toBeVisible();
  await page.getByRole("button", { name: "队伍与对局" }).click();
  await expect(
    page.getByRole("link", { name: "队伍", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "Toggle Sidebar" }).click();
  await page.getByRole("button", { name: "赛题与环境" }).click();
  await expect(
    page.getByRole("link", { name: "环境", exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: "环境", exact: true }).click();
  await expect(page).toHaveURL(/\/environments$/);
});

test("sidebar toggle shares the campaign switcher row", async ({ page }) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  const header = page.locator('[data-slot="sidebar-header"]');
  const toggle = header.getByRole("button", { name: "Toggle Sidebar" });
  const switcher = header.getByRole("button", { name: /春季攻防演练.*比赛/ });
  const toggleBox = await toggle.boundingBox();
  const switcherBox = await switcher.boundingBox();
  expect(toggleBox).not.toBeNull();
  expect(switcherBox).not.toBeNull();
  expect(
    Math.abs(
      toggleBox!.y +
        toggleBox!.height / 2 -
        switcherBox!.y -
        switcherBox!.height / 2,
    ),
  ).toBeLessThan(8);
  await toggle.click();
  await expect(toggle).toBeVisible();
  await toggle.click();
  await expect(switcher).toBeVisible();
});
