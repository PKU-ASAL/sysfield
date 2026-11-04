import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
test("platform displays measured node usage and missing CPU explicitly", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/platform/resource-history?**", (r) =>
    r.fulfill({ json: { points: [], contributors: [], step_seconds: 30 } }),
  );
  await page.route("**/v1/platform/resource-usage", (r) =>
    r.fulfill({
      json: {
        nodes: [
          {
            host_id: "host-1",
            campaign_id: "l1",
            team_id: "team-a",
            assignment_id: "a1",
            generation: "0",
            node: "web",
            sample_success: true,
            cpu_cores: null,
            memory_bytes: 104857600,
            memory_limit_bytes: 805306368,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/platform/resources", (r) =>
    r.fulfill({
      json: { cpu_percent: null, memory_percent: null, sla_percent: 99 },
    }),
  );
  await page.goto("/match/admin");
  await expect(
    page.getByRole("cell", { name: "100.0 MiB", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "暂无采样", exact: true }),
  ).toBeVisible();
});

test("resource history switches metric tabs and shows peak attribution", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/platform/resource-history?**", (r) =>
    r.fulfill({
      json: {
        step_seconds: 30,
        points: [
          {
            timestamp: 1800000000,
            cpu: 2,
            memory: 1,
            nodes: 2,
            environments: 1,
            coverage: 100,
          },
          {
            timestamp: 1800000030,
            cpu: 5,
            memory: 3,
            nodes: 4,
            environments: 2,
            coverage: 100,
          },
        ],
        contributors: [
          { team_id: "team-a", assignment_id: "a1", node: "web", cpu: 3 },
        ],
      },
    }),
  );
  await page.route("**/v1/platform/resource-usage", (r) =>
    r.fulfill({ json: { nodes: [] } }),
  );
  await page.route("**/v1/platform/resources", (r) => r.fulfill({ json: {} }));
  await page.goto("/match/admin");
  const expectedTimes = await page.evaluate(() =>
    [1800000000, 1800000030].map((timestamp) =>
      new Date(timestamp * 1000).toLocaleString("zh-CN"),
    ),
  );
  for (const metric of ["CPU", "内存", "并发", "峰值分析"]) {
    await page.getByRole("tab", { name: metric, exact: true }).click();
    const chart = page.getByRole("tabpanel").getByRole("application");
    await chart.focus();
    await chart.press("ArrowRight");
    const tooltip = page
      .getByRole("tabpanel")
      .locator(".recharts-tooltip-wrapper");
    await expect(tooltip).toBeVisible();
    await expect(tooltip).not.toContainText("Invalid Date");
    await expect(tooltip).toContainText(new RegExp(expectedTimes.join("|")));
  }
  await page.getByRole("tab", { name: "峰值分析" }).click();
  await expect(page.getByText("CPU 峰值时刻 · Top 节点")).toBeVisible();
  await expect(page.getByText("3.000 核")).toBeVisible();
  await page.getByRole("tab", { name: "内存", exact: true }).click();
  await expect(page.getByRole("tabpanel")).toContainText("内存工作集");
});
