import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
test("admin can reach announcement form and publish", async ({ page }) => {
  await mock(page);
  const items: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/announcements", async (r) => {
    if (r.request().method() === "POST") {
      items.push({
        id: 1,
        ...r.request().postDataJSON(),
        published_at: "2026-09-16T00:00:00Z",
        pinned: false,
      });
      return r.fulfill({ status: 201, json: items[0] });
    }
    return r.fulfill({ json: { announcements: items } });
  });
  await page.goto("/match/admin/campaigns/l1");
  await page.getByRole("link", { name: "管理公告" }).click();
  await page.getByLabel("公告标题").fill("赛程安排");
  await page.getByLabel("公告内容").fill("明天开放新赛题");
  await page.getByRole("button", { name: "发布公告", exact: true }).click();
  await expect(page.getByText("赛程安排", { exact: true })).toBeVisible();
});
test("contestant can read all announcements and sees empty state", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/announcements", (r) =>
    r.fulfill({ json: { announcements: [] } }),
  );
  await page.goto("/match/campaigns/l1/challenges");
  await page.getByRole("link", { name: "公告", exact: true }).click();
  await expect(page.getByText("暂无公告", { exact: true })).toBeVisible();
  await page.route("**/announcements", (r) =>
    r.fulfill({
      json: {
        announcements: Array.from({ length: 4 }, (_, i) => ({
          id: i,
          title: `通知${i}`,
          content: `内容${i}`,
          published_at: "2026-09-16T00:00:00Z",
          pinned: false,
        })),
      },
    }),
  );
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(page.getByText("通知3", { exact: true })).toBeVisible();
});
