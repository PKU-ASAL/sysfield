import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

const campaigns = Array.from({ length: 25 }, (_, i) => ({
  ...campaign,
  id: `camp-${i + 1}`,
  name: `演练${String(i + 1).padStart(2, "0")}`,
  state: "committed",
}));

for (const refresh of ["poll", "button", "open"] as const) {
  test(`campaign pagination survives ${refresh} refresh`, async ({ page }) => {
    await page.clock.install();
    await mock(page);
    let reads = 0;
    let opened = false;
    await page.route("**/v1/campaigns", (route) => {
      reads++;
      return route.fulfill({
        json: {
          campaigns: campaigns.map((c) => ({
            ...c,
            state: c.id === "camp-11" && opened ? "open" : c.state,
          })),
        },
      });
    });
    await page.route("**/v1/campaigns/camp-11/open", (route) => {
      opened = true;
      return route.fulfill({ json: { state: "open" } });
    });
    await page.goto("/admin/campaigns");
    await page.getByRole("button", { name: "下一页", exact: true }).click();
    await expect(
      page.getByText("共 25 项 · 第 2 / 3 页", { exact: true }),
    ).toBeVisible();
    const before = reads;
    if (refresh === "poll") await page.clock.fastForward(15000);
    if (refresh === "button")
      await page.getByRole("button", { name: "刷新", exact: true }).click();
    if (refresh === "open") {
      await page.getByRole("button", { name: "演练11的更多操作" }).click();
      await page.getByRole("menuitem", { name: "开赛", exact: true }).click();
      await page.getByRole("button", { name: "确认开赛", exact: true }).click();
    }
    await expect.poll(() => reads).toBeGreaterThan(before);
    await expect(
      page.getByText("共 25 项 · 第 2 / 3 页", { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("link", { name: "演练11", exact: true }),
    ).toBeVisible();
    if (refresh === "open")
      await expect(
        page.getByRole("row").filter({ hasText: "演练11" }),
      ).toContainText("进行中");
  });
}

test("campaign filters reset pagination and shrinking results use the last valid page", async ({
  page,
}) => {
  await mock(page);
  let count = 25;
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({ json: { campaigns: campaigns.slice(0, count) } }),
  );
  await page.goto("/admin/campaigns");
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await page.getByPlaceholder("搜索比赛名称").fill("演练25");
  await expect(
    page.getByText("共 1 项 · 第 1 / 1 页", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "演练25", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "清除筛选" }).click();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  await page.getByRole("button", { name: "下一页", exact: true }).click();
  count = 12;
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(
    page.getByText("共 12 项 · 第 2 / 2 页", { exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "演练11", exact: true }),
  ).toBeVisible();
});
