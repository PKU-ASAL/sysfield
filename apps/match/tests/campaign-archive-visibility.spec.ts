import { expect, test } from "@playwright/test";
import { campaign, mock } from "./fixtures";

test("campaign list hides archived history without hiding closed campaigns", async ({
  page,
}) => {
  await mock(page);
  const writes: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/v1/") && request.method() !== "GET") {
      writes.push(request.method() + " " + request.url());
    }
  });
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          campaign,
          { ...campaign, id: "closed", name: "已结束测试", state: "closed" },
          {
            ...campaign,
            id: "old",
            name: "历史归档测试",
            state: "archived",
            cleanup_state: "complete",
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns");
  await expect(
    page.getByRole("link", { name: campaign.name, exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "已结束测试", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "历史归档测试", exact: true }),
  ).toHaveCount(0);
  await page
    .getByRole("button", { name: "显示已归档（1）", exact: true })
    .click();
  await expect(page).toHaveURL(/show_archived=1/);
  await expect(
    page.getByRole("link", { name: "历史归档测试", exact: true }),
  ).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("link", { name: "历史归档测试", exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "隐藏已归档", exact: true }).click();
  await expect(page).not.toHaveURL(/show_archived=1/);
  await page.reload();
  await expect(
    page.getByRole("link", { name: "历史归档测试", exact: true }),
  ).toHaveCount(0);
  expect(writes).toEqual([]);
});

test("all-archived campaigns remain accessible from the empty current view", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          { ...campaign, state: "archived", cleanup_state: "complete" },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns");
  await expect(page.getByText("暂无未归档比赛", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "显示已归档（1）", exact: true })
    .click();
  await expect(
    page.getByRole("link", { name: campaign.name, exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: `${campaign.name}的更多操作` })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "导出归档", exact: true }),
  ).toBeEnabled();
});
