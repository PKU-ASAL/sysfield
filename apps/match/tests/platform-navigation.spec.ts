import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("platform navigation separates overview, campaigns and user management", async ({
  page,
}) => {
  await mock(page);
  let scenarioReads = 0;
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/v1/scenarios") scenarioReads++;
  });
  await page.route("**/v1/platform/observation-health", (r) =>
    r.fulfill({
      json: {
        source_ready: true,
        archive_bytes: 2147483648,
        archive_quota_bytes: 8589934592,
        filesystem_available_bytes: 10737418240,
        seal_failed: false,
        compression_queued: 2,
        compression_leased: 1,
        compression_failed: 0,
        catalog_sealed: 3,
        catalog_compressed: 7,
      },
    }),
  );
  await page.route("**/v1/platform/resources", (r) =>
    r.fulfill({
      json: { cpu_percent: 25.5, memory_percent: null, sla_percent: 99.2 },
    }),
  );
  await page.goto("/admin");
  await expect(page.getByRole("heading", { name: "平台概况" })).toBeVisible();
  await expect(page.getByText("25.5%", { exact: true })).toBeVisible();
  await expect(page.getByText("观测归档", { exact: true })).toBeVisible();
  await expect(
    page.getByText("2.00 GiB / 8.00 GiB", { exact: true }),
  ).toBeVisible();
  await expect(
    page
      .locator('[data-slot="card"]')
      .filter({ has: page.getByText("内存使用率", { exact: true }) })
      .getByText("暂无采样", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "导入赛题" })).toHaveCount(0);
  expect(scenarioReads).toBe(0);
  await page.getByRole("link", { name: "赛题列表", exact: true }).click();
  await expect(page).toHaveURL("/admin/scenarios");
  await expect(
    page.getByRole("heading", { name: "赛题列表", exact: true, level: 1 }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "导入赛题" })).toBeVisible();
  await expect(
    page.getByRole("link", { name: "赛题列表", exact: true }),
  ).toHaveAttribute("aria-current", "page");
  await page.reload();
  await expect(page.getByRole("button", { name: "导入赛题" })).toBeVisible();
  await page.getByRole("link", { name: "比赛列表", exact: true }).click();
  await expect(page.getByRole("table")).toBeVisible();
  await page.getByRole("button", { name: "春季攻防演练的更多操作" }).click();
  await expect(
    page.getByRole("menuitem", { name: "归档", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("menuitem", { name: "开赛", exact: true }),
  ).toBeDisabled();
  await page.keyboard.press("Escape");
  await page.getByRole("link", { name: "用户管理", exact: true }).click();
  await expect(page.getByRole("heading", { name: "账户审批" })).toBeVisible();
});
test("campaign announcement entry is discoverable", async ({ page }) => {
  await mock(page);
  await page.route("**/announcements", (r) =>
    r.fulfill({ json: { announcements: [] } }),
  );
  await page.goto("/admin/campaigns/l1");
  await page.getByRole("link", { name: "公告", exact: true }).click();
  await expect(page.getByRole("heading", { name: "比赛公告" })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "发布公告", exact: true }),
  ).toBeVisible();
});

test("observation health exposes freshness, manual refresh and bounded capacity estimate", async ({
  page,
}) => {
  await mock(page);
  let reads = 0;
  await page.route("**/v1/platform/observation-health", (r) => {
    reads++;
    return r.fulfill({
      json: {
        source_ready: true,
        source_checked_at: "2026-10-17T00:00:00Z",
        archive_bytes: 1,
        archive_quota_bytes: 1000,
        filesystem_available_bytes: 1000,
        time_to_full_seconds: 3600,
        seal_failed: false,
        compression_queued: 0,
        compression_leased: 0,
        compression_failed: 0,
        catalog_sealed: 1,
        catalog_compressed: 1,
      },
    });
  });
  await page.goto("/admin");
  await expect(page.getByText(/采集源检查时间/)).toBeVisible();
  await expect(page.getByText(/预计剩余 60 分钟/)).toBeVisible();
  const before = reads;
  await page.getByRole("button", { name: "刷新观测健康" }).click();
  await expect.poll(() => reads).toBeGreaterThan(before);
});

test("missing capacity estimate stays unknown and failed refresh is visible", async ({
  page,
}) => {
  await mock(page);
  let reads = 0;
  await page.route("**/v1/platform/observation-health", (r) => {
    reads++;
    return reads > 1
      ? r.fulfill({ status: 503, json: { error: "观测健康不可用" } })
      : r.fulfill({
          json: {
            source_ready: true,
            archive_bytes: 0,
            archive_quota_bytes: 1000,
            filesystem_available_bytes: 1000,
            time_to_full_seconds: null,
            seal_failed: false,
            compression_queued: 0,
            compression_leased: 0,
            compression_failed: 0,
            catalog_sealed: 0,
            catalog_compressed: 0,
          },
        });
  });
  await page.goto("/admin");
  await expect(page.getByText("容量耗尽时间暂无可靠估算")).toBeVisible();
  await page.getByRole("button", { name: "刷新观测健康" }).click();
  await expect(page.getByText("观测健康不可用", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("button", { name: "刷新观测健康" }),
  ).toBeEnabled();
});

test("disabled observation stops polling and displays a distinct state", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  let reads = 0;
  await page.route("**/v1/platform/observation-health", (route) => {
    reads++;
    return route.fulfill({ json: { enabled: false } });
  });
  await page.goto("/admin");
  await expect(page.getByText("本实例未启用观测采集")).toBeVisible();
  await page.clock.fastForward(61000);
  expect(reads).toBe(1);
  await expect(page.getByRole("button", { name: "刷新观测健康" })).toHaveCount(
    0,
  );
  await expect(page.getByText(/健康数据最后获取/)).toHaveCount(0);
});
