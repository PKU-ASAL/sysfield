import { test, expect } from "@playwright/test";
test("public sites do not request auth and share cross-application navigation", async ({
  page,
}) => {
  const requests: string[] = [];
  page.on("request", (r) => {
    if (/\/(auth|v1)\//.test(r.url())) requests.push(r.url());
  });
  for (const url of ["/", "/project", "/about", "/benchmark/"]) {
    await page.goto(url);
    await expect(page.locator("h1")).toBeVisible();
    await expect(page.locator('a[href^="/match/"]')).toHaveCount(
      url === "/" ? 1 : 0,
    );
    await expect(page.locator('.portal-header a[href^="/match/"]')).toHaveCount(
      0,
    );
    if (url === "/")
      await expect(page.locator('.portal-live a[href^="/match/"]')).toHaveText(
        "参加比赛",
      );
  }
  expect(requests).toEqual([]);
  await page
    .getByRole("navigation", { name: "网站导航" })
    .locator("summary")
    .click();
  await page.getByRole("link", { name: "比赛概览", exact: true }).click();
  await expect(page).toHaveURL("/");
  await expect(page.locator(".portal-competition-menu")).toHaveClass(
    /is-active/,
  );
});
test("benchmark controls and unavailable results survive independent deployment", async ({
  page,
}) => {
  await page.goto("/benchmark");
  await expect(page).toHaveURL(/\/benchmark\/$/);
  await expect(page.getByRole("status")).toHaveText("待更新评测结果");
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await page.getByRole("button", { name: "横轴：成本" }).click();
  await expect(page.locator("figcaption")).toContainText("成本");
  await page.reload();
  await expect(page.locator("h1")).toBeVisible();
});
test("legacy links preserve query and missing assets are not HTML", async ({
  request,
}) => {
  const r = await request.get("/auth/continue?choose=1", { maxRedirects: 0 });
  expect(r.headers().location).toBe("/match/auth/continue?choose=1");
  for (const prefix of ["", "/match", "/benchmark"])
    expect((await request.get(prefix + "/assets/missing.js")).status()).toBe(
      404,
    );
});

test("agent brand SVGs load as images", async ({ page }) => {
  await page.goto("/");
  await expect(page.locator(".agt-avatar img").first()).toBeVisible();
  for (const mark of ["openai", "deepseek", "claude"]) {
    const result = await page.evaluate(async (name) => {
      const image = new Image();
      image.src = `/agent-marks/${name}.svg`;
      await image.decode();
      return image.naturalWidth > 0 && image.naturalHeight > 0;
    }, mark);
    expect(result).toBe(true);
  }
});

test("every public tab returns to the landing page through competition navigation", async ({
  page,
}) => {
  for (const path of ["/project", "/about", "/benchmark/"]) {
    await page.goto(path);
    await page
      .getByRole("navigation", { name: "网站导航" })
      .locator("summary")
      .click();
    await page.getByRole("link", { name: "比赛概览", exact: true }).click();
    await expect(page).toHaveURL("/");
    await expect(page.getByRole("heading", { level: 1 })).toHaveText(
      "Agent 原生的攻防竞赛与评测平台",
    );
  }
});

test("Astro public pages contain content without JavaScript and unknown routes return 404", async ({
  browser,
  request,
}) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  for (const path of ["/", "/project", "/about"]) {
    await page.goto("http://127.0.0.1:4188" + path);
    await expect(page.locator("h1")).toBeVisible();
    await expect(
      page.getByRole("navigation", { name: "网站导航" }),
    ).toBeVisible();
  }
  await context.close();
  expect((await request.get("/not-a-page")).status()).toBe(404);
});
