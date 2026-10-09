import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
test("administrator can discover, approve and follow a durable reset", async ({
  page,
}) => {
  await mock(page);
  let status = "awaiting_approval";
  await page.route("**/v1/assignments/a1/reset-requests", (route) =>
    route.fulfill({
      json: {
        requests: [
          { id: "reset-1", status, reason: "题目服务崩溃", old_generation: 0 },
        ],
      },
    }),
  );
  await page.route("**/v1/reset-requests/reset-1/approve", (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    status = "running";
    return route.fulfill({ json: { id: "reset-1", status } });
  });
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("题目服务崩溃", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "批准重置" }).click();
  await expect(page.getByText("撤销与清理中", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "批准重置" })).toHaveCount(0);
  await expect(page.getByText("已完成", { exact: true })).toHaveCount(0);
});
test("failed reset history read is not an empty history", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/assignments/a1/reset-requests", (route) =>
    route.fulfill({
      status: 503,
      json: { error: "request store unavailable" },
    }),
  );
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("request store unavailable")).toBeVisible();
  await expect(page.getByText("暂无重置请求")).toHaveCount(0);
});
