import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("archived export remains available after reopening the dialog", async ({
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
  await page.route("**/v1/campaigns/l1/exports", (route) =>
    route.fulfill({
      json: {
        exports: [
          {
            id: "00000000-0000-0000-0000-000000000001",
            campaign_id: "l1",
            status: "ready",
            created_at: "2026-10-13T00:00:00Z",
            artifact_sha256: "a".repeat(64),
            artifact_bytes: 100,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/archive-exports/*/download-token", (route) =>
    route.fulfill({
      json: { token: "one-job-token", expires_at: "2026-10-13T00:10:00Z" },
    }),
  );
  await page.goto("/match/admin/campaigns?show_archived=1");
  await page
    .getByRole("button", { name: `${campaign.name}的更多操作` })
    .click();
  await page.getByRole("menuitem", { name: "导出归档" }).click();
  await expect(page.getByText(/状态：\s*已完成/)).toBeVisible();
  await page.getByRole("button", { name: "生成下载凭据" }).click();
  await expect(page.getByText("one-job-token")).toBeVisible();
  await page.keyboard.press("Escape");
  await page
    .getByRole("button", { name: `${campaign.name}的更多操作` })
    .click();
  await page.getByRole("menuitem", { name: "导出归档" }).click();
  await expect(page.getByText(/状态：\s*已完成/)).toBeVisible();
  await expect(page.getByRole("button", { name: "创建导出任务" })).toHaveCount(
    0,
  );
});
