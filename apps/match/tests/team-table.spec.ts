import { test, expect } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { mock, campaign } from "./fixtures";

test.beforeEach(async ({ page }) => {
  await mock(page);
  const teams = Array.from({ length: 63 }, (_, index) => ({
    id: `team-${index}`,
    name: `${index < 60 ? "目标" : "其他"}队伍${index}`,
    activated: index === 59,
  }));
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, teams } }),
  );
  await page.route("**/v1/campaigns/l1/teams/invitations", (route) => {
    const ids = route.request().postDataJSON().team_ids as string[];
    return route.fulfill({
      json: {
        issued: ids.map((id) => ({
          team_id: id,
          name: id,
          invitation: `invite-${id}`,
          expires_at: "2099-01-01T00:00:00Z",
        })),
        skipped: [],
      },
    });
  });
  await page.goto("/admin/campaigns/l1/participants");
});

test("all filtered selection exports every eligible team across pages", async ({
  page,
}) => {
  await page.getByPlaceholder("筛选队伍名称").fill("目标");
  await page.getByRole("checkbox", { name: "选择当前页未激活队伍" }).check();
  await expect(page.getByText(/已选 10 队/)).toBeVisible();
  await page.getByRole("button", { name: "选择全部筛选结果（59）" }).click();
  await expect(page.getByText(/已选 59 队/)).toBeVisible();
  const download = page.waitForEvent("download");
  const request = page.waitForRequest(
    (request) =>
      request.url().endsWith("/teams/invitations") &&
      request.method() === "POST",
  );
  await page.getByRole("button", { name: /导出激活链接/ }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认", exact: true })
    .click();
  expect((await request).postDataJSON().team_ids).toEqual(
    Array.from({ length: 59 }, (_, index) => `team-${index}`),
  );
  const csv = await readFile((await (await download).path())!, "utf8");
  expect(csv.trim().split(/\r?\n/)).toHaveLength(60);
  expect(csv).toContain("invite-team-58");
});

test("50 rows fit a scrolling table and page selection survives pagination", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  await page.getByRole("combobox", { name: "每页记录数" }).click();
  await page.getByRole("option", { name: "50 条", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveCount(50);
  await page.getByRole("checkbox", { name: "选择当前页未激活队伍" }).check();
  await expect(page.getByText(/已选 50 队/)).toBeVisible();
  const scroll = page.getByRole("region", { name: "数据表格" });
  const box = await scroll.boundingBox();
  expect(box!.height).toBeGreaterThan(150);
  expect(
    await scroll.evaluate(
      (element) => element.scrollHeight > element.clientHeight,
    ),
  ).toBe(true);
  await scroll.evaluate((element) => {
    element.scrollTop = element.scrollHeight;
  });
  await expect(
    page.getByRole("checkbox", { name: "选择当前页未激活队伍" }),
  ).toBeInViewport();
  await expect(
    page.getByRole("button", { name: "下一页", exact: true }),
  ).toBeInViewport();
  expect(
    await page.evaluate(() => document.documentElement.scrollHeight),
  ).toBeLessThanOrEqual(901);
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveCount(13);
  expect(await scroll.evaluate((element) => element.scrollTop)).toBe(0);
  await expect(page.getByText(/已选 50 队/)).toBeVisible();
  await page.getByRole("checkbox", { name: "选择当前页未激活队伍" }).check();
  await expect(page.getByText(/已选 62 队/)).toBeVisible();
  await page.getByRole("combobox", { name: "每页记录数" }).click();
  await page.getByRole("option", { name: "25 条", exact: true }).click();
  await expect(
    page.getByText("共 63 项 · 第 1 / 3 页", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/已选 62 队/)).toBeVisible();
});

test("small screens keep table controls reachable without horizontal page overflow", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 667 });
  await page.getByRole("combobox", { name: "每页记录数" }).click();
  await page.getByRole("option", { name: "50 条", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveCount(50);
  const allFiltered = page
    .locator('[data-slot="data-table-toolbar"]')
    .getByRole("button", { name: "选择全部筛选结果（62）" });
  await allFiltered.click();
  await expect(page.getByText(/已选 62 队/)).toBeVisible();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await expect(page.locator("tbody tr")).toHaveCount(13);
  const scroll = page.getByRole("region", { name: "数据表格" });
  expect((await scroll.boundingBox())!.height).toBeGreaterThan(80);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(390);
});
