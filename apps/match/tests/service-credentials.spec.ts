import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("admin manages only selected campaign services without exposing old secrets", async ({
  page,
}) => {
  await mock(page, "admin");
  await page.route("**/v1/platform/service-credentials*", (route) =>
    route.fulfill({
      json: {
        credentials: [
          {
            id: "svc-1",
            name: "分析服务",
            subject_id: "analysis",
            campaign_id: "l1",
            issuer_id: "other-admin",
            scopes: ["analysis:observations:read"],
            created_at: "2026-11-01T00:00:00Z",
            expires_at: "2027-01-01T00:00:00Z",
            status: "active",
          },
        ],
      },
    }),
  );
  await page.goto("/admin/service-credentials?campaign=l1");
  await expect(page.getByRole("heading", { name: "服务凭据" })).toBeVisible();
  await expect(
    page.getByText("analysis:observations:read", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("other-admin", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "撤销", exact: true }),
  ).toBeVisible();
});
