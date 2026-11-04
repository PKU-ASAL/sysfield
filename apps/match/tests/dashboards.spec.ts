import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("campaign entry resolves identity without requiring scoreboard", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.goto("/match/?campaign=l1");
  await expect(page).toHaveURL("/match/campaigns/l1/challenges");
  await expect(
    page.getByRole("heading", { name: "我的对局", exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: /继续当前赛题/ }).click();
  await expect(page).toHaveURL("/match/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("button", { name: "下载 WireGuard 配置" }),
  ).toBeVisible();
  await expect(page.getByText("高档答案")).toHaveCount(0);
});

test("campaign scoreboard excludes other campaigns and reports failed refresh", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/scoreboard", (route) =>
    route.fulfill({
      json: {
        standings: [
          {
            pos: 1,
            name: "本场队伍",
            campaign_id: "l2",
            score: 50,
            members: [],
          },
          {
            pos: 2,
            name: "其他比赛队伍",
            campaign_id: "l1",
            score: 40,
            members: [],
          },
        ],
      },
    }),
  );
  await page.route("**/v1/scoreboard/history", (route) =>
    route.fulfill({
      json: {
        series: [
          {
            name: "本场队伍",
            campaign_id: "l2",
            points: [{ t: 1700000000, score: 50 }],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l2/scoreboard");
  await expect(
    page.getByRole("cell", { name: "本场队伍", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "其他比赛队伍", exact: true }),
  ).toHaveCount(0);
  await expect(page.locator('[data-slot="chart"]')).toBeVisible();
  await page.route("**/v1/scoreboard", (route) =>
    route.fulfill({ status: 503, json: { error: "暂不可用" } }),
  );
  await page.getByRole("button", { name: "刷新", exact: true }).click();
  await expect(page.getByRole("alert")).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "本场队伍", exact: true }),
  ).toBeVisible();
});

test("availability uses route campaign and shows unknown samples", async ({
  page,
}) => {
  await mock(page);
  const requested: string[] = [];
  await page.route("**/v1/sla?**", (route) => {
    const id = new URL(route.request().url()).searchParams.get("campaign_id")!;
    requested.push(id);
    return route.fulfill({
      json: {
        campaign_id: id,
        window_seconds: 3600,
        environments: [
          {
            topology: "env",
            team_id: "第二队",
            services: [{ service: "web", node: "", uptime: 0, segments: [] }],
          },
        ],
      },
    });
  });
  await page.goto("/match/admin/campaigns/l2/availability");
  await expect(page.getByText("第二队", { exact: true })).toBeVisible();
  expect(requested.length).toBeGreaterThan(0);
  expect(new Set(requested)).toEqual(new Set(["l2"]));
  await expect(page.getByText("暂无采样", { exact: true })).toBeVisible();
});

for (const width of [375, 768, 1440]) {
  for (const theme of ["light", "dark"]) {
    test(`dashboards fit ${width}px in ${theme} theme`, async ({
      page,
    }, testInfo) => {
      const errors: string[] = [];
      page.on("pageerror", (error) => errors.push(error.message));
      await page.setViewportSize({ width, height: 1000 });
      await mock(page);
      await page.addInitScript(
        (theme) => localStorage.setItem("sysfield_match_theme", theme),
        theme,
      );
      const series = ["蓝队", "红队", "青队"].map((name, index) => ({
        name,
        campaign_id: "l1",
        points: Array.from({ length: 8 }, (_, i) => ({
          t: 1789365600 + i * 600,
          score: i * (20 + index * 15),
        })),
      }));
      await page.route("**/v1/scoreboard", (route) =>
        route.fulfill({
          json: {
            standings: series.map((s, i) => ({
              pos: i + 1,
              name: s.name,
              campaign_id: "l1",
              score: s.points[7].score,
              members: [],
            })),
          },
        }),
      );
      await page.route("**/v1/scoreboard/history", (route) =>
        route.fulfill({ json: { series } }),
      );
      await page.route("**/v1/sla?**", (route) =>
        route.fulfill({
          json: {
            campaign_id: "l1",
            window_seconds: 3600,
            environments: [
              {
                topology: "training-network",
                team_id: "蓝队",
                services: [
                  {
                    service: "Web 门户",
                    node: "web",
                    uptime: 1,
                    segments: [{ up: true, duration_seconds: 3600 }],
                  },
                  {
                    service: "数据库",
                    node: "db",
                    uptime: 0.75,
                    segments: [
                      { up: true, duration_seconds: 2700 },
                      { up: false, duration_seconds: 900 },
                    ],
                  },
                  {
                    service: "监控服务",
                    node: "monitor",
                    uptime: 0,
                    segments: [],
                  },
                ],
              },
            ],
          },
        }),
      );
      for (const section of ["", "/scoreboard", "/availability"]) {
        await page.goto(`/match/admin/campaigns/l1${section}`);
        if (section === "/availability") {
          await expect(
            page.getByRole("list", { name: "Web 门户 最近检查" }),
          ).toBeVisible();
        } else if (section === "/scoreboard") {
          await expect(page.locator('[data-slot="chart"]')).toBeVisible();
          await expect(page.locator(".recharts-surface").first()).toBeVisible();
        }
        expect(
          await page.evaluate(
            () => document.documentElement.scrollWidth <= innerWidth,
          ),
        ).toBe(true);
        await page.screenshot({
          path: testInfo.outputPath(`${section.slice(1) || "overview"}.png`),
          fullPage: true,
        });
      }
      expect(errors).toEqual([]);
    });
  }
}

test("a team with only a final sample remains visible in a mixed chart", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/scoreboard", (route) =>
    route.fulfill({ json: { standings: [] } }),
  );
  await page.route("**/v1/scoreboard/history", (route) =>
    route.fulfill({
      json: {
        series: [
          {
            name: "持续得分队",
            campaign_id: "l1",
            points: [
              { t: 1000, score: 10 },
              { t: 2000, score: 20 },
            ],
          },
          {
            name: "首次得分队",
            campaign_id: "l1",
            points: [{ t: 2000, score: 15 }],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/scoreboard");
  await expect(page.locator(".recharts-line-dot")).toBeVisible();
});

test("late SLA response cannot replace a newer time window", async ({
  page,
}) => {
  await mock(page);
  let release = () => {};
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  let slowStarted = false;
  let slowFinished = false;
  await page.route("**/v1/sla?**", async (route) => {
    const slow =
      new URL(route.request().url()).searchParams.get("window") === "1h";
    if (slow) {
      slowStarted = true;
      await gate;
    }
    await route.fulfill({
      json: {
        campaign_id: "l1",
        window_seconds: slow ? 3600 : 21600,
        environments: [
          {
            topology: slow ? "旧窗口结果" : "新窗口结果",
            team_id: "",
            services: [],
          },
        ],
      },
    });
    if (slow) slowFinished = true;
  });
  await page.goto("/match/admin/campaigns/l1/availability");
  await expect.poll(() => slowStarted).toBe(true);
  await page.getByRole("button", { name: "6 小时", exact: true }).click();
  await expect(page.getByText(/新窗口结果 · 最近 6 小时/)).toBeVisible();
  release();
  await expect.poll(() => slowFinished).toBe(true);
  await expect(page.getByText(/旧窗口结果/)).toHaveCount(0);
  await expect(page.getByText(/新窗口结果 · 最近 6 小时/)).toBeVisible();
});

test("global SLA shows all environments as a selectable matrix", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/sla?campaign_id=**", async (route) => {
    const campaign = new URL(route.request().url()).searchParams.get(
      "campaign_id",
    );
    await route.fulfill({
      json: {
        campaign_id: campaign,
        window_seconds: 3600,
        environments: [
          {
            topology: `env-${campaign}`,
            team_id: "第一队",
            services: [
              {
                service: "web",
                node: "web",
                uptime: 1,
                segments: [
                  { up: true, duration_seconds: 1800 },
                  { up: false, duration_seconds: 300 },
                  { up: true, duration_seconds: 1500 },
                ],
              },
            ],
          },
        ],
      },
    });
  });
  await page.goto("/match/admin/sla");
  await expect(page.getByText(/env-l1/)).toBeVisible();
  await expect(page.getByText(/所有环境可用性/)).toHaveCount(0);
  await expect(page.getByText(/春季攻防演练.*第一队/)).toBeVisible();
  await expect(page.getByText(/夏季演练.*第一队/)).toBeVisible();
  await expect(page.getByRole("combobox", { name: "查看比赛" })).toBeVisible();
});

test("selected platform SLA does not depend on other campaigns", async ({
  page,
}) => {
  await mock(page);
  const requested: string[] = [];
  await page.route("**/v1/sla?**", async (route) => {
    const id =
      new URL(route.request().url()).searchParams.get("campaign_id") ?? "";
    requested.push(id);
    if (id === "l2")
      return route.fulfill({
        status: 503,
        json: { error: "other campaign unavailable" },
      });
    return route.fulfill({
      json: {
        campaign_id: id,
        window_seconds: 3600,
        environments: [
          { topology: "selected-environment", team_id: "第一队", services: [] },
        ],
      },
    });
  });
  await page.goto("/match/admin/sla?campaign=l1");
  await expect(page.getByText("selected-environment")).toBeVisible();
  expect(new Set(requested)).toEqual(new Set(["l1"]));
});

test("campaign SLA uses Kuma detail cards with service status", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/sla?**", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        window_seconds: 3600,
        environments: [
          {
            topology: "training-network",
            team_id: "第一队",
            services: [
              {
                service: "Web 门户",
                node: "web",
                uptime: 1,
                checks: [
                  { timestamp: 1789365600, status: "up", response_ms: 12 },
                ],
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/availability");
  await expect(page.getByText(/training-network · 最近 1 小时/)).toBeVisible();
  await expect(page.getByText("Web 门户", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("listitem", { name: /Web 门户.*up/ }),
  ).toBeVisible();
  await expect(page.getByText("100.0%", { exact: true })).toBeVisible();
});
