import { test, expect, type Page } from "@playwright/test";

const campaign = {
  id: "l1",
  name: "春季攻防演练",
  state: "open",
  disclosure: "low",
  window_open_at: "2026-09-13T08:00:00Z",
  window_close_at: "2026-09-14T08:00:00Z",
  teams: [{ id: "team-a", name: "第一队" }],
  scenarios: [
    { revision_id: "rev-1", display_name: "边界门户" },
    { revision_id: "rev-2", display_name: "订单服务" },
  ],
};
const assignments = [
  {
    assignment_id: "a1",
    team_id: "team-a",
    scenario_revision_id: "rev-1",
    phase: "ready",
    outcome: "ready",
    active: true,
    failure_message: null,
  },
  {
    assignment_id: "a2",
    team_id: "team-a",
    scenario_revision_id: "rev-2",
    phase: "gone",
    outcome: "destroyed",
    active: false,
    failure_message: null,
  },
];
async function mock(page: Page, role: "admin" | "contestant" = "admin") {
  await page.route("**/auth/session", route => route.fulfill({json: {
    enabled: true, user: {student_id: "test-user",name:"第一队",role}, csrf_token:"csrf-fixture",
    memberships: role === "contestant" ? [{campaign_id:"l1",team_id:"team-a",campaign_name:campaign.name,team_name:"第一队"}] : [],
    selected: role === "contestant" ? {campaign_id:"l1",team_id:"team-a"} : null,
  }}));
  await page.route("**/v1/**", async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    let body: unknown = {};
    if (path === "/v1/campaigns")
      body = {
        campaigns: [campaign, { ...campaign, id: "l2", name: "夏季演练" }],
      };
    else if (path === "/v1/campaigns/l1" || path === "/v1/campaigns/l2")
      body = { ...campaign, id: path.split("/").pop() };
    else if (path.endsWith("/assignments"))
      body = { assignments, ready_count: 1, failed_count: 0 };
    else if (path.endsWith("/teams/import"))
      body = { imported: 1, total: 2, failures: ["第 2 行：学号格式错误"] };
    else if (path.endsWith("/teams")) body = { teams: campaign.teams };
    else if (path === "/v1/contestant/me")
      body = {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments,
      };
    else if (path.includes("score"))
      return route.fulfill({
        status: 503,
        json: { error: "计分服务暂不可用" },
      });
    else if (path.includes("/sla"))
      body = { campaign_id: "l1", window_seconds: 3600, environments: [] };
    else if (path === "/v1/scenarios")
      body = {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户", difficulty: "L1" },
        ],
      };
    else if (path.startsWith("/v1/scenarios/"))
      body = {
        revision_id: "rev-1",
        name: "边界门户",
        description: "保护边界服务",
        task_low: "基础任务",
        task_mid: "中档提示",
        task_high: "高档答案",
      };
    else if (path.endsWith("/package"))
      body = {
        task: "基础任务",
        wireguard_config: "[Interface]\nPrivateKey = fixture",
        assignment_id: "a1",
      };
    await route.fulfill({ json: body });
  });
}

test("admin deep links survive reload and browser history", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants");
  await expect(
    page.getByRole("heading", { name: "参赛队伍", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("第一队", { exact: true })).toBeVisible();
  await page.reload();
  await expect(
    page.getByRole("heading", { name: "参赛队伍", exact: true }),
  ).toBeVisible();
  await page
    .getByRole("link", { name: "环境管理", exact: true })
    .first()
    .click();
  await expect(page).toHaveURL(/\/environments$/);
  await page.goBack();
  await expect(
    page.getByRole("heading", { name: "参赛队伍", exact: true }),
  ).toBeVisible();
});

test("overview contains summary rather than import and whole environment table", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1");
  await expect(
    page.getByRole("heading", { name: "比赛概览", exact: true }),
  ).toBeVisible();
  await expect(page.locator("textarea")).toHaveCount(0);
  await expect(
    page.getByRole("columnheader", { name: "assignment_id" }),
  ).toHaveCount(0);
});

test("campaign entry resolves identity without requiring scoreboard", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.goto("/?campaign=l1");
  await expect(page).toHaveURL("/campaigns/l1/challenges");
  await expect(
    page.getByRole("heading", { name: "赛题", exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: /继续当前赛题/ }).click();
  await expect(page).toHaveURL("/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("button", { name: "下载接入配置" }),
  ).toBeVisible();
  await expect(page.getByText("高档答案")).toHaveCount(0);
});

test("mismatched contestant identity never renders another campaign", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.goto("/campaigns/l2/challenges");
  await expect(
    page.getByText("当前身份不属于这场比赛", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("link", { name: /继续当前赛题/ })).toHaveCount(0);
});

test("partial import retains input and exposes row failures", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants/import");
  await page.getByLabel("参加者名单").fill("2000010001,张三\n2000010002,李四");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByText("第 2 行：学号格式错误", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "返回修改" }).click();
  await expect(page.getByLabel("参加者名单")).toHaveValue(/2000010001/);
});

test("unknown routes show a recovery path", async ({ page }) => {
  await mock(page);
  await page.goto("/admin/does-not-exist");
  await expect(page.getByText("找不到这个页面", { exact: true })).toBeVisible();
});

for (const width of [375, 768, 1440]) {
  test(`contestant layout fits ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await mock(page, "contestant");
    await page.goto("/campaigns/l1/challenges/a1");
    await expect(
      page.getByRole("button", { name: "下载接入配置" }),
    ).toBeVisible();
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  });
}

for (const width of [375, 1440]) {
  test(`campaign switcher opens and switches without crashing at ${width}px`, async ({
    page,
  }) => {
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    await page.setViewportSize({ width, height: 900 });
    await mock(page);
    await page.goto("/admin/campaigns/l1/participants");
    if (width < 768)
      await page.getByRole("button", { name: "Toggle Sidebar" }).click();
    await expect(page.getByText("管理控制台", { exact: true })).toHaveCount(0);
    await page.getByRole("button", { name: /春季攻防演练.*比赛/ }).click();
    await expect(
      page.getByRole("menuitem", { name: /夏季演练/ }),
    ).toBeVisible();
    await page.getByRole("menuitem", { name: /夏季演练/ }).click();
    await expect(page).toHaveURL("/admin/campaigns/l2/participants");
    await expect(
      page.getByRole("heading", { name: "参赛队伍", exact: true }),
    ).toBeVisible();
    if (width < 768)
      await page.getByRole("button", { name: "Toggle Sidebar" }).click();
    await page.getByRole("link", { name: "返回整体管理", exact: true }).click();
    await expect(page).toHaveURL("/admin");
    if (width < 768)
      await page.getByRole("button", { name: "Toggle Sidebar" }).click();
    await expect(page.getByText("管理控制台", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("link", { name: "返回整体管理", exact: true }),
    ).toHaveCount(0);
    expect(errors).toEqual([]);
  });
}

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
  await page.goto("/admin/campaigns/l2/scoreboard");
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
  await page.goto("/admin/campaigns/l2/availability");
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
        (theme) => localStorage.setItem("cyberfield_theme", theme),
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
        await page.goto(`/admin/campaigns/l1${section}`);
        if (section === "/availability") {
          await expect(
            page.getByRole("list", { name: "Web 门户 最近检查" }),
          ).toBeVisible();
        } else {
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

test("switcher supports keyboard selection and escape restores focus", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants");
  const trigger = page.getByRole("button", { name: /春季攻防演练.*比赛/ });
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("menu")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(trigger).toBeFocused();
  await page.keyboard.press("Enter");
  await page.getByRole("menuitem", { name: /夏季演练/ }).focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL("/admin/campaigns/l2/participants");
});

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
  await page.goto("/admin/campaigns/l1/scoreboard");
  await expect(page.locator(".recharts-line-dot")).toBeVisible();
});

test("contestant dashboards use contestant credentials and endpoints", async ({
  page,
}) => {
  await mock(page, "contestant");
  const wrongRequests: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (
      [
        "/v1/scoreboard",
        "/v1/scoreboard/history",
        "/v1/sla",
        "/v1/campaigns",
      ].includes(path)
    )
      wrongRequests.push(path);
  });
  await page.route("**/v1/contestant/scoreboard", (route) => {
    expect(route.request().headers()["authorization"]).toBe(
      "Bearer cyberfield.l1.team-a.signature",
    );
    return route.fulfill({
      json: {
        standings: [
          { name: "第一队", campaign_id: "l1", pos: 1, score: 10, members: [] },
        ],
      },
    });
  });
  await page.goto("/campaigns/l1/scoreboard");
  await expect(
    page.getByRole("cell", { name: "第一队", exact: true }),
  ).toBeVisible();
  await page.getByRole("link", { name: "服务状态", exact: true }).click();
  await expect(
    page.getByText("该比赛暂无环境或 SLA 数据", { exact: true }),
  ).toBeVisible();
  expect(wrongRequests).toEqual([]);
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
  await page.goto("/admin/campaigns/l1/availability");
  await expect.poll(() => slowStarted).toBe(true);
  await page.getByRole("button", { name: "6 小时", exact: true }).click();
  await expect(page.getByText("新窗口结果", { exact: true })).toBeVisible();
  release();
  await expect.poll(() => slowFinished).toBe(true);
  await expect(page.getByText("旧窗口结果", { exact: true })).toHaveCount(0);
  await expect(page.getByText("新窗口结果", { exact: true })).toBeVisible();
});

test("ready environment cannot download until administrator opens campaign", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, state: "committed" } }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("button", { name: "下载接入配置", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText("比赛尚未开放接入，请联系管理员开赛。"),
  ).toBeVisible();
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
  await page.goto("/admin/sla");
  await expect(page.getByText(/env-l1/)).toBeVisible();
  await expect(page.getByText(/所有环境可用性/)).toHaveCount(0);
  await expect(page.getByText(/春季攻防演练.*第一队/)).toBeVisible();
  await expect(page.getByText(/夏季演练.*第一队/)).toBeVisible();
  await expect(page.getByRole("combobox", { name: "查看比赛" })).toBeVisible();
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
                segments: [{ up: true, duration_seconds: 3600 }],
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/availability");
  await expect(
    page.getByText("training-network", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("Web 门户", { exact: true })).toBeVisible();
  await expect(page.getByText("正常", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("100.0%", { exact: true })).toBeVisible();
});

test("competition code stays visible after reload and resets explicitly", async ({
  page,
}) => {
  await mock(page);
  let code = "panda-river-quick-fox";
  await page.route("**/v1/campaigns/l1/access-code", (route) =>
    route.fulfill({ json: { access_code: code, configured: true } }),
  );
  await page.route("**/v1/campaigns/l1/access-code/reset", (route) => {
    code = "alpha-basil-crane-delta";
    return route.fulfill({ json: { access_code: code, configured: true } });
  });
  await page.goto("/admin/campaigns/l1/access");
  await expect(page.getByText(code, { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByText(code, { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "重置比赛码", exact: true }).click();
  await page.getByRole("button", { name: "确认", exact: true }).click();
  await expect(
    page.getByText("alpha-basil-crane-delta", { exact: true }),
  ).toBeVisible();
});
for (const [label, filename] of [
  ["WireGuard 配置 · wg0.conf", "wg0.conf"],
  ["赛题任务 · AGENTS.md", "AGENTS.md"],
  ["全部打包 · ZIP", "access-package.zip"],
]) {
  test(`download selects ${filename}`, async ({ page }) => {
    await mock(page, "contestant");
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({
        json: {
          ...campaign,
          window_open_at: "2020-01-01T00:00:00Z",
          window_close_at: "2099-01-01T00:00:00Z",
        },
      }),
    );
    await page.route("**/v1/contestant/assignments/a1/package", (route) =>
      route.fulfill({
        json: {
          wireguard_config: "fixture-profile",
          agents_md: "# Task\nAuthorized task",
          bundle_zip_base64: "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA==",
        },
      }),
    );
    await page.goto("/campaigns/l1/challenges/a1");
    await page
      .getByRole("button", { name: "下载接入配置", exact: true })
      .click();
    const downloaded = page.waitForEvent("download");
    await page.getByRole("menuitem", { name: label, exact: true }).click();
    expect((await downloaded).suggestedFilename()).toBe(filename);
  });
}
