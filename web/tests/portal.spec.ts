import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("public home and navigation pages are available without login", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  let requests = 0;
  await page.route("**/v1/contestant/campaigns", (r) => {
    requests++;
    return r.fulfill({ json: { campaigns: [] } });
  });
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "Agent 原生的攻防竞赛与评测平台" }),
  ).toBeVisible();
  await expect(page.getByText("登录后查看活跃比赛")).toBeVisible();
  for (const [name, path, heading] of [
    ["比赛", "/competitions", "比赛"],
    ["产品", "/product", "面向 Agent 训练与评测的交互环境基础设施"],
    ["评测", "/benchmark", "面向复杂网络与防御对抗的 Agent 能力评测"],
    ["关于", "/about", "关于我们"],
  ]) {
    await page
      .getByRole("navigation", { name: "网站导航" })
      .getByRole("link", { name, exact: true })
      .click();
    await expect(page).toHaveURL(new RegExp(path + "$"));
    await expect(
      page.getByRole("heading", { name: heading, exact: true, level: 1 }),
    ).toBeVisible();
  }
  expect(requests).toBe(0);
});

test("hero only displays open competitions and preserves campaign auth destination", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/campaigns", (r) =>
    r.fulfill({
      json: {
        campaigns: [
          {
            id: "live",
            name: "正在进行的比赛",
            state: "open",
            mode: "offensive",
            joined: true,
            assignment_count: 2,
          },
          {
            id: "old",
            name: "已归档比赛",
            state: "archived",
            joined: true,
            assignment_count: 1,
          },
        ],
      },
    }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: /正在进行的比赛/ }),
  ).toBeVisible();
  await expect(page.getByText("已归档比赛")).toHaveCount(0);
  await expect(
    page.getByRole("link", { name: /正在进行的比赛/ }),
  ).toHaveAttribute("href", /auth\/continue\?return_to=/);
});

test("empty and failed competition states are distinct and failure is retryable", async ({
  page,
}) => {
  await mock(page, "contestant");
  let failed = true;
  await page.route("**/v1/contestant/campaigns", (r) =>
    failed
      ? r.fulfill({ status: 503, json: { error: "列表暂时不可用" } })
      : r.fulfill({ json: { campaigns: [] } }),
  );
  await page.goto("/");
  await expect(page.getByText("比赛列表暂时无法加载")).toBeVisible();
  failed = false;
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await expect(page.getByText("暂无进行中的比赛")).toBeVisible();
});

test("explicit signup keeps the chooser and legacy team sessions skip user-only lists", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        user: { id: "team:one", role: "contestant", name: "队伍" },
        selected: { campaign_id: "legacy", team_id: "one" },
      },
    }),
  );
  let requests = 0;
  await page.route("**/v1/contestant/campaigns", (r) => {
    requests++;
    return r.fulfill({ status: 401, json: { error: "unauthorized" } });
  });
  await page.goto("/competitions");
  await expect(page.getByRole("link", { name: "参加比赛" })).toHaveAttribute(
    "href",
    "/auth/continue?choose=1",
  );
  await expect(
    page.getByRole("link", { name: "进入队伍比赛" }),
  ).toHaveAttribute("href", "/campaigns/legacy/challenges");
  expect(requests).toBe(0);
});

test("research introduction and team attribution appear on the intended pages", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("heading", {
      name: "比赛概览",
      exact: true,
    }),
  ).toBeVisible();
  await page.goto("/about");
  await expect(page.getByRole("region", { name: "实验室介绍" })).toBeVisible();
  await expect(page.getByText("李锭团队", { exact: true })).toHaveCount(0);
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  }
});

test("product catalogue links public repos and keeps sysfield unpublished", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/product");
  await expect(
    page.getByRole("heading", { name: "sysbox", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "sysfield", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "sysarmor", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: /查看 sysbox 的 GitHub/ }),
  ).toHaveAttribute("href", "https://github.com/PKU-ASAL/sysbox");
  await expect(
    page.getByRole("link", { name: /查看 sysarmor 的 GitHub/ }),
  ).toHaveAttribute("href", "https://github.com/PKU-ASAL/sysarmor");
  await expect(page.getByText("待开源", { exact: true })).toBeVisible();
  await expect(
    page.getByRole("link", { name: "sysarmor 项目主页（新窗口）" }),
  ).toHaveAttribute("href", "https://sysarmor.pku.edu.cn");
  await expect(
    page
      .locator(".repository-grid .catalog-card-actions")
      .getByRole("link", { name: "参加比赛", exact: true }),
  ).toHaveAttribute("href", "/auth/continue?choose=1");
  await expect(
    page.locator('a[href="https://github.com/PKU-ASAL/sysbox"]'),
  ).toHaveCount(1);
  await expect(
    page.locator('a[href="https://github.com/PKU-ASAL/sysarmor"]'),
  ).toHaveCount(1);

  await expect(
    page.locator('a[href*="github.com"]').filter({ hasText: "GitHub" }),
  ).toHaveCount(2);
  await expect(
    page
      .getByRole("navigation", { name: "网站导航" })
      .getByRole("link", { name: "贡献", exact: true }),
  ).toHaveCount(0);
  await expect(
    page
      .getByRole("navigation", { name: "页脚导航" })
      .getByRole("link", { name: "贡献", exact: true }),
  ).toHaveCount(0);
  for (const width of [320, 390, 768, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  }
});

test("public pages share one participation entry without repeated closing calls to action", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  for (const path of [
    "/",
    "/competitions",
    "/product",
    "/benchmark",
    "/about",
  ]) {
    await page.goto(path);
    await expect(
      page
        .locator(".portal-header")
        .getByRole("link", { name: "参加比赛", exact: true }),
    ).toHaveCount(1);
    await expect(page.locator('a[href^="/auth/continue"]')).toHaveCount(
      path === "/product" ? 2 : 1,
    );
    await expect(page.getByText("明确结果边界", { exact: true })).toHaveCount(
      0,
    );
    await expect(
      page.locator(".products-research,.about-participate"),
    ).toHaveCount(0);
  }
});

test("short portal pages fit desktop and footer sits at viewport bottom", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1366, height: 768 });
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  for (const route of ["/competitions", "/product"]) {
    await page.goto(route);
    await expect(page.locator("h1")).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() => {
          const footer = document
            .querySelector(".portal-footer")!
            .getBoundingClientRect();
          return (
            Math.abs(footer.bottom - innerHeight) < 2 &&
            document.documentElement.scrollHeight <= innerHeight + 1
          );
        }),
      )
      .toBe(true);
  }
});

test("footer follows long content without overlapping on mobile", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  for (const route of [
    "/competitions",
    "/product",
    "/benchmark",
    "/about",
    "/",
  ]) {
    await page.goto(route);
    await expect(page.locator("h1")).toBeVisible();
    const layout = await page.evaluate(() => ({
      mainBottom: document.querySelector("main")!.getBoundingClientRect()
        .bottom,
      footerTop: document
        .querySelector(".portal-footer")!
        .getBoundingClientRect().top,
      footerBottom:
        document.querySelector(".portal-footer")!.getBoundingClientRect()
          .bottom + scrollY,
      pageHeight: document.documentElement.scrollHeight,
      overflow: document.documentElement.scrollWidth > innerWidth,
      position: getComputedStyle(document.querySelector(".portal-footer")!)
        .position,
    }));
    expect(layout.footerTop).toBeGreaterThanOrEqual(layout.mainBottom - 1);
    expect(Math.abs(layout.footerBottom - layout.pageHeight)).toBeLessThan(2);
    expect(layout.overflow).toBe(false);
    expect(layout.position).not.toBe("fixed");
  }
});

test("evaluation skeleton is an unpublished state with working category filters", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/benchmark");
  await expect(page.getByRole("status")).toContainText("待更新评测结果");
  await expect(page.locator(".evaluation-table tbody tr")).toHaveCount(12);
  await expect(
    page.locator('.evaluation-table [data-slot="skeleton"]'),
  ).toHaveCount(108);
  await page.getByRole("button", { name: "多步规划", exact: true }).click();
  await expect(
    page.getByRole("table", { name: "多步规划评测结果占位" }),
  ).toBeVisible();
  await page.getByLabel("搜索 Agent 或模型").fill("test-agent");
  await expect(page.getByRole("status")).toContainText(
    "暂无“test-agent”的评测记录",
  );
  await page.getByRole("button", { name: "隐藏筛选", exact: true }).click();
  await expect(page.getByRole("navigation", { name: "评测维度" })).toHaveCount(
    0,
  );
  await page.getByRole("button", { name: "显示筛选", exact: true }).click();
  await expect(
    page.getByRole("navigation", { name: "评测维度" }),
  ).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

test("benchmark switches Rank and Pareto without fabricating results", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/benchmark");
  await expect(page.getByRole("table")).toBeVisible();
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await expect(
    page.getByRole("figure", { name: "综合 Pareto 结果占位" }),
  ).toBeVisible();
  await expect(page.getByRole("table")).toHaveCount(0);
  await page.getByRole("button", { name: "多步规划", exact: true }).click();
  await expect(
    page.getByRole("figure", { name: "多步规划 Pareto 结果占位" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "隐藏筛选", exact: true }).click();
  await page.getByRole("button", { name: "Rank", exact: true }).click();
  await expect(
    page.getByRole("table", { name: "多步规划评测结果占位" }),
  ).toBeVisible();
});

test("Pareto axis switches between time and cost and preserves choice", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/benchmark");
  await expect(page.getByText("首批评测完成后公布版本与结果。")).toHaveCount(0);
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await expect(page.locator(".evaluation-pareto figcaption")).toContainText(
    "耗时",
  );
  await page.getByRole("button", { name: "横轴：成本", exact: true }).click();
  await expect(page.locator(".evaluation-pareto figcaption")).toContainText(
    "成本",
  );
  await page.getByRole("button", { name: "Rank", exact: true }).click();
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "横轴：成本", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await page.getByRole("button", { name: "横轴：耗时", exact: true }).click();
  await expect(page.locator(".evaluation-pareto figcaption")).toContainText(
    "耗时",
  );
});

test("benchmark keeps view controls in sidebar and scrolls rows under a sticky header", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.setViewportSize({ width: 1366, height: 768 });
  await page.goto("/benchmark");
  await expect(
    page
      .locator(".evaluation-sidebar")
      .getByRole("button", { name: "Rank", exact: true }),
  ).toBeVisible();
  const scroller = page.locator(
    '.evaluation-table [data-slot="table-container"]',
  );
  expect(
    await scroller.evaluate((el) => el.scrollHeight > el.clientHeight),
  ).toBe(true);
  await scroller.evaluate((el) => {
    el.scrollTop = 240;
    el.scrollLeft = 80;
  });
  const headerTop = await page
    .locator(".evaluation-table th")
    .first()
    .evaluate((el) => el.getBoundingClientRect().top);
  const scrollTop = await scroller.evaluate(
    (el) => el.getBoundingClientRect().top,
  );
  expect(Math.abs(headerTop - scrollTop)).toBeLessThan(2);
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await expect(page.getByRole("figure")).toBeVisible();
  await expect(page.getByRole("button", { name: "横轴：成本" })).toBeVisible();
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

test("home presents competition features while about focuses on sourced research", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "比赛特点", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "复杂多跳网络", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("heading", { name: "比赛做什么", exact: true }),
  ).toHaveCount(0);
  await page.goto("/about");
  await expect(
    page.getByRole("heading", { name: "我们关注的两类挑战", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("link", { name: /查看详情：北京大学计算机学院研究报道/ }),
  ).toHaveAttribute("href", "https://cs.pku.edu.cn/cse/info/1003/1326.htm");
  await expect(page.locator(".lab-work")).not.toContainText("2023 年报道");
  await expect(page.locator(".lab-platform")).toHaveCount(0);
});

test("portal branding and invitation instructions match the event", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  for (const route of [
    "/",
    "/competitions",
    "/product",
    "/benchmark",
    "/about",
  ]) {
    await page.goto(route);
    await expect(page.locator("h1")).toBeVisible();
    await expect(page).toHaveTitle("sysfield");
    await expect(page.locator(".portal-brand").first()).toHaveText("sysfield");
    expect(await page.locator("body").innerText()).not.toMatch(/CyberField/i);
  }
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: "比赛概览", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".home-enrollment")).toContainText(
    "主办方分配的账号",
  );
  await expect(page.locator(".home-enrollment")).not.toContainText("比赛码");
  await expect(
    page.locator("[aria-labelledby=home-overview-title] > header"),
  ).toContainText("任务成果与行动隐蔽性");
});

test("about uses balanced publication cards ordered newest first", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.setViewportSize({ width: 1366, height: 768 });
  await page.goto("/about");
  await expect(page.locator(".lab-publication")).toHaveCount(9);
  await expect(page.locator(".lab-publication time")).toHaveText([
    "2026",
    "2025",
    "2025",
    "2025",
    "2025",
    "2024",
    "2024",
    "2023",
    "2023",
  ]);
  await expect(page.locator(".lab-identity")).not.toContainText("李锭");
  const cards = await page.locator(".lab-publication").evaluateAll((nodes) =>
    nodes.map((n) => ({
      w: n.getBoundingClientRect().width,
      h: n.getBoundingClientRect().height,
    })),
  );
  expect(
    Math.max(...cards.map((c) => c.w)) - Math.min(...cards.map((c) => c.w)),
  ).toBeLessThan(1);
  expect(
    Math.max(...cards.map((c) => c.h)) - Math.min(...cards.map((c) => c.h)),
  ).toBeLessThan(1);
});

test("legacy evaluation route redirects to benchmark", async ({ page }) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/evaluation");
  await expect(page).toHaveURL(/\/benchmark$/);
  await expect(
    page.getByRole("heading", {
      name: "sysfield benchmark",
      exact: true,
      level: 2,
    }),
  ).toBeVisible();
});
