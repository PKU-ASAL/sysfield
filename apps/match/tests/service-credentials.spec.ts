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

test("service identity must be a bare identifier so the B-board publisher can match it", async ({
  page,
}) => {
  await mock(page, "admin");
  await page.route("**/v1/platform/service-credentials*", (route) =>
    route.fulfill({ json: { credentials: [] } }),
  );
  const posted: Array<Record<string, unknown>> = [];
  await page.route("**/v1/credentials", async (route) => {
    posted.push(route.request().postDataJSON());
    await route.fulfill({ json: { token: "shown-once" } });
  });
  await page.goto("/admin/service-credentials?campaign=l1");
  await page.getByLabel("凭据名称").fill("scorer-1120");

  // A description typed into the identity field becomes part of the identity.
  await page.getByLabel("服务身份").fill("评分服务scorer");
  await page.getByRole("button", { name: "签发", exact: true }).click();
  await expect(page.getByText("服务身份只能是英文标识")).toBeVisible();
  expect(posted).toHaveLength(0);

  await page.getByLabel("服务身份").fill(" scorer ");
  await page.getByRole("button", { name: "签发", exact: true }).click();
  await expect.poll(() => posted.length).toBe(1);
  expect(posted[0].service).toBe("scorer");
});
