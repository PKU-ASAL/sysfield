import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("team page shows access details and copies link with code", async ({
  page,
}) => {
  await mock(page);
  await page.context().grantPermissions(["clipboard-read", "clipboard-write"]);
  let resets = 0;
  await page.route("**/access-code", (r) =>
    r.fulfill({
      json: { configured: true, access_code: "alpha-beta-gamma-delta" },
    }),
  );
  await page.route("**/access-code/reset", (r) => {
    resets++;
    return r.fulfill({ json: {} });
  });
  await page.goto("/admin/campaigns/l1/participants");
  const access = page.getByRole("region", { name: "参赛准入" });
  const link = page.getByLabel("参赛链接", { exact: true });
  const code = page.getByLabel("比赛码", { exact: true });
  await expect(link).toBeVisible();
  await expect(code).toHaveValue("alpha-beta-gamma-delta");
  await access.getByRole("button", { name: "复制准入信息" }).click();
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toContain("alpha-beta-gamma-delta");
  await expect
    .poll(() => page.evaluate(() => navigator.clipboard.readText()))
    .toContain("/?campaign=l1");
  await access.getByRole("button", { name: "重置比赛码", exact: true }).click();
  expect(resets).toBe(0);
  await page
    .getByRole("dialog")
    .getByRole("button", { name: "取消", exact: true })
    .click();
  expect(resets).toBe(0);
});

test("environment shows real nodes and reverse chronological timeline", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/assignments/a1", (r) =>
    r.fulfill({
      json: {
        assignment_id: "a1",
        campaign_id: "l1",
        team_id: "team-a",
        scenario_revision_id: "rev-1",
        phase: "ready",
        outcome: "ready",
        conditions: [
          {
            type: "Ready",
            status: "True",
            reason: "Converged",
            message: "running",
            failed_checks: [],
          },
        ],
        events: [
          {
            occurred_at: "2026-09-15T00:00:00Z",
            actor: "reconciler",
            from_phase: "gone",
            to_phase: "converging",
            reason: "开始准备",
            message: "",
          },
          {
            occurred_at: "2026-09-15T00:01:00Z",
            actor: "reconciler",
            from_phase: "converging",
            to_phase: "ready",
            reason: "就绪确认",
            message: "",
          },
        ],
        topology: {
          name: "fixture",
          nodes: [
            { name: "web-node", address: "10.0.0.2", state: "running" },
            { name: "database-node", address: "10.0.0.3", state: "running" },
          ],
        },
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("web-node", { exact: true })).toBeVisible();
  await expect(page.getByText("database-node", { exact: true })).toBeVisible();
  const timeline = page.getByRole("list", { name: "生命周期时间线" });
  await expect(timeline.getByRole("listitem").first()).toContainText(
    "就绪确认",
  );
  await expect(page.locator(".react-flow__edge")).toHaveCount(0);
});

test("environment detail leads with status and avoids repeated empty metrics", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 800 });
  await mock(page);
  await page.route("**/v1/assignments/a1", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        campaign_id: "l1",
        team_id: "team-a",
        scenario_revision_id: "rev-1",
        ready_deadline_at: "2099-01-01T00:00:00Z",
        phase: "ready",
        outcome: "ready",
        topology: { name: "cf-test-g0", nodes: [] },
        conditions: [],
        events: [],
        failure_class: null,
        failure_message: null,
      },
    }),
  );
  await page.route("**/v1/platform/resource-usage?**", (route) =>
    route.fulfill({
      json: {
        nodes: [
          {
            host_id: "host-1",
            campaign_id: "l1",
            team_id: "team-a",
            assignment_id: "a1",
            generation: "1",
            node: "web",
            cpu_cores: 0.18,
            memory_bytes: 188743680,
            memory_limit_bytes: 536870912,
            sample_success: true,
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/environments/a1");
  const status = page.getByText("当前状态", { exact: true });
  const reset = page.getByText("重置请求", { exact: true });
  await expect(status).toBeVisible();
  await expect(reset).toBeVisible();
  expect((await status.boundingBox())!.y).toBeLessThan(
    (await reset.boundingBox())!.y,
  );
  await expect(
    page.getByRole("button", { name: "重置", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByText("暂无采样", { exact: true })).toHaveCount(0);
  const usage = page.getByRole("table").first();
  await expect(usage.getByRole("columnheader", { name: "节点" })).toBeVisible();
  await expect(usage.getByRole("columnheader", { name: "比赛" })).toHaveCount(
    0,
  );
  expect((await usage.boundingBox())!.width).toBeGreaterThan(500);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);
});

test("environment table resolves and filters scenario names", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/environments");
  await expect(
    page.getByRole("columnheader", { name: "赛题名称" }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toBeVisible();
  await page.getByPlaceholder("筛选赛题名称").fill("订单");
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toHaveCount(0);
});

test("environment refresh sits with table filters and reloads assignments", async ({
  page,
}) => {
  await mock(page);
  let reads = 0;
  page.on("request", (request) => {
    if (new URL(request.url()).pathname === "/v1/campaigns/l1/assignments")
      reads++;
  });
  await page.goto("/admin/campaigns/l1/environments");
  const toolbar = page.locator('[data-slot="data-table-toolbar"]');
  await expect(toolbar.getByPlaceholder("筛选赛题名称")).toBeVisible();
  const refresh = toolbar.getByRole("button", { name: "刷新环境" });
  await expect(refresh.locator("svg")).toBeVisible();
  await expect(refresh).toHaveText("");
  await refresh.click();
  await expect.poll(() => reads).toBeGreaterThan(1);
});

test("environment more menu navigates and resets only after confirmation", async ({
  page,
}) => {
  await mock(page);
  let calls = 0;
  await page.route("**/v1/assignments/a1/reset", (route) => {
    calls++;
    expect(route.request().headers()["idempotency-key"]).toBeTruthy();
    expect(route.request().postDataJSON().reason).toBeTruthy();
    return route.fulfill({
      status: 202,
      json: { id: "reset-1", status: "pending", old_generation: 0 },
    });
  });
  await page.goto("/admin/campaigns/l1/environments");
  const trigger = page.getByRole("button", {
    name: "第一队 · 边界门户的更多操作",
  });
  await trigger.click();
  await expect(page.getByRole("menuitem", { name: "查看详情" })).toBeVisible();
  await page.getByRole("menuitem", { name: "重置环境" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  expect(calls).toBe(0);
  await page.getByRole("button", { name: "取消", exact: true }).click();
  expect(calls).toBe(0);
  await trigger.click();
  await page.getByRole("menuitem", { name: "重置环境" }).click();
  await page.getByRole("button", { name: "确认重置", exact: true }).click();
  await expect.poll(() => calls).toBe(1);
});

test("table menu trigger forwards its DOM ref and supports keyboard", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/environments");
  const trigger = page.getByRole("button", {
    name: "第一队 · 边界门户的更多操作",
  });
  await expect(trigger).toHaveCount(1);
  await expect(trigger.locator("button")).toHaveCount(0);
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  await expect(page.getByRole("menuitem", { name: "查看详情" })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await trigger.click();
  await page.getByRole("menuitem", { name: "查看详情" }).click();
  await expect(page).toHaveURL(/environments\/a1$/);
});

test("campaign menu has one trigger and opens archive action", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns");
  const trigger = page.getByRole("button", { name: "春季攻防演练的更多操作" });
  await expect(trigger).toHaveCount(1);
  await expect(trigger.locator("button")).toHaveCount(0);
  await trigger.click();
  await expect(
    page.getByRole("menuitem", { name: "归档", exact: true }),
  ).toBeVisible();
});

test("environment list has compact SLA and resizable version column", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/environments");
  await expect(
    page.getByRole("columnheader", { name: "SLA · 24 小时" }),
  ).toBeVisible();
  const version = page.getByRole("columnheader", { name: "版本" });
  const before = (await version.boundingBox())!.width;
  const handle = page.getByRole("separator", {
    name: "调整 scenario_revision_id 列宽",
  });
  const box = (await handle.boundingBox())!;
  await page.mouse.move(box.x + 2, box.y + 10);
  await page.mouse.down();
  await page.mouse.move(box.x + 102, box.y + 10);
  await page.mouse.up();
  expect((await version.boundingBox())!.width).toBeGreaterThan(before + 50);
  await expect(page.getByLabel("近24小时 SLA")).toHaveCount(2);
  await expect(
    page.getByRole("heading", { name: "服务状态", exact: true }),
  ).toHaveCount(0);
});

test("SLA stays attached to assignment across repeated sorting", async ({
  page,
}) => {
  await mock(page);
  const timestamp = Math.floor(Date.now() / 1000) - 60;
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: [
          {
            assignment_id: "a1",
            team_id: "A-team",
            scenario_revision_id: "rev-1",
            topology_name: "top-a",
            phase: "ready",
            outcome: "ready",
          },
          {
            assignment_id: "a2",
            team_id: "Z-team",
            scenario_revision_id: "rev-2",
            topology_name: "top-z",
            phase: "failed",
            outcome: "failed",
          },
        ],
      },
    }),
  );
  await page.route("**/v1/sla?**", (r) =>
    r.fulfill({
      json: {
        window_seconds: 86400,
        environments: [
          {
            topology: "top-a",
            team_id: "A-team",
            services: [
              {
                service: "web",
                uptime: 1,
                checks: [{ timestamp, status: "up" }],
                segments: [],
              },
            ],
          },
          {
            topology: "top-z",
            team_id: "Z-team",
            services: [
              {
                service: "web",
                uptime: 0,
                checks: [{ timestamp, status: "down" }],
                segments: [],
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/environments");
  const rows = page.locator("tbody tr");
  async function check() {
    await expect(
      rows
        .filter({ hasText: "A-team" })
        .locator('[aria-label="近24小时 SLA"] span')
        .last(),
    ).toHaveAttribute("title", /正常/);
    await expect(
      rows
        .filter({ hasText: "Z-team" })
        .locator('[aria-label="近24小时 SLA"] span')
        .last(),
    ).toHaveAttribute("title", /中断/);
  }
  await check();
  for (let i = 0; i < 4; i++) {
    await page.getByRole("button", { name: "队伍", exact: true }).click();
    await check();
  }
  for (let i = 0; i < 4; i++) {
    await page
      .getByRole("button", { name: "SLA · 24 小时", exact: true })
      .click();
    await check();
    await expect(rows.first()).toContainText(i % 2 === 0 ? "Z-team" : "A-team");
  }
});

test("campaign overview shows scores while challenges only shows scenarios", async ({
  page,
}) => {
  await mock(page);
  await page.route(/\/v1\/scoreboard\/history(?:\?.*)?$/, (r) =>
    r.fulfill({ json: { series: [] } }),
  );
  await page.route(/\/v1\/scoreboard\/snapshot(?:\?.*)?$/, (r) =>
    r.fulfill({ json: { standings: [] } }),
  );
  await page.goto("/admin/campaigns/l1");
  await expect(page.getByText("得分趋势", { exact: true })).toBeVisible();
  await expect(
    page
      .getByRole("tabpanel", { name: "A 榜" })
      .locator('[data-slot="card-title"]'),
  ).toHaveText(["得分趋势", "A 榜 · Flag 成绩"]);
  await page.goto("/admin/campaigns/l1/challenges");
  await expect(
    page.getByRole("heading", { name: "赛题", exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("heading", { name: "比赛概览" })).toHaveCount(0);
});

test("environment list displays and filters by team name", async ({ page }) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/environments");
  const team = page.getByRole("cell", { name: "第一队", exact: true }).first();
  await expect(team).toBeVisible();
  await page.getByPlaceholder("筛选队伍", { exact: true }).fill("第一队");
  await expect(team).toBeVisible();
  await expect(
    page.getByRole("button", { name: "第一队 · 边界门户的更多操作" }),
  ).toBeVisible();
  await page.getByPlaceholder("筛选队伍", { exact: true }).fill("其他队伍");
  await expect(
    page.getByRole("cell", { name: "第一队", exact: true }),
  ).toHaveCount(0);
});

test("environment list falls back to team ID when its name is unavailable", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, teams: [] } }),
  );
  await page.goto("/admin/campaigns/l1/environments");
  await expect(
    page.getByRole("cell", { name: "team-a", exact: true }).first(),
  ).toBeVisible();
  await page.getByPlaceholder("筛选队伍", { exact: true }).fill("team-a");
  await expect(
    page.getByRole("button", { name: "team-a · 边界门户的更多操作" }),
  ).toBeVisible();
});
