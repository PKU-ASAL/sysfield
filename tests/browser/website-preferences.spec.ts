import { test, expect } from "@playwright/test";

test("language switch preserves the page and English is rendered without JavaScript", async ({
  page,
  browser,
}) => {
  for (const path of ["/", "/project", "/about"]) {
    await page.goto(path);
    await page.getByRole("link", { name: "Switch to English" }).click();
    await expect(page).toHaveURL(path === "/" ? "/en/" : "/en" + path);
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
    await page.locator(".portal-competition-menu summary").click();
    await expect(
      page.getByRole("link", { name: "Overview", exact: true }),
    ).toHaveAttribute("href", "/en/");
    await page.getByRole("link", { name: "切换为中文" }).click();
    await expect(page).toHaveURL(path);
  }
  const context = await browser.newContext({ javaScriptEnabled: false });
  const staticPage = await context.newPage();
  await staticPage.goto("http://127.0.0.1:4188/en/project");
  await expect(staticPage.locator("h1")).toHaveText(
    "Interactive infrastructure for agent training and evaluation",
  );
  await context.close();
});

test("theme follows system and manual preference persists through navigation and reload", async ({
  page,
}) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByLabel("颜色主题").click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.goto("/about");
  await expect(page.getByLabel("颜色主题")).toHaveAttribute(
    "data-preference",
    "light",
  );
  await page.reload();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.getByLabel("颜色主题").click();
  await page.getByLabel("颜色主题").click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.emulateMedia({ colorScheme: "light" });
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
});

test("English demo translates every step in both views without hydration errors", async ({
  page,
}) => {
  const errors: string[] = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/en/");
  await page.locator(".agt-card").first().waitFor();
  for (const view of ["Attack view", "Defense view"]) {
    await page.getByRole("button", { name: view, exact: true }).click();
    for (let i = 0; i < 5; i++) {
      expect(await page.locator(".env-figure").innerText()).not.toMatch(
        /[\u4e00-\u9fff]/,
      );
      const next = page.getByRole("button", { name: "Next step", exact: true });
      if (await next.isEnabled()) await next.click();
    }
  }
  expect(errors).toEqual([]);
});

test("both languages and themes fit narrow screens", async ({ page }) => {
  for (const width of [320, 390, 768, 1366]) {
    await page.setViewportSize({ width, height: 844 });
    for (const path of [
      "/",
      "/en/",
      "/project",
      "/en/project",
      "/about",
      "/en/about",
    ]) {
      await page.goto(path);
      for (let attempt = 0; attempt < 3; attempt++) {
        if (
          (await page.locator("html").getAttribute("data-theme-preference")) ===
          "dark"
        )
          break;
        await page.locator("[data-theme-toggle]").click();
      }
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
        `${width} ${path}`,
      ).toBe(true);
      await expect(page.locator(".portal-header-actions")).toBeVisible();
    }
  }
});

test("dark navigation has no full-width background", async ({ page }) => {
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/en/");
  await expect(page.locator(".portal-header nav")).toHaveCSS(
    "background-color",
    "rgba(0, 0, 0, 0)",
  );
  await expect(page.locator('.portal-live a[href^="/match/"]')).toHaveCount(1);
  await expect(page.locator('.portal-header a[href^="/match/"]')).toHaveCount(
    0,
  );
});

test("competition menu links to the GeekGame 2026 information page and keeps match entry in the card", async ({
  page,
}) => {
  await page.goto("/");
  await page.locator(".portal-competition-menu").locator("summary").click();
  await expect(
    page.getByRole("link", { name: /GeekGame 2026/ }),
  ).toHaveAttribute("href", "/competitions/geekgame-2026");
  await page.getByRole("link", { name: /GeekGame 2026/ }).click();
  await expect(page).toHaveURL("/competitions/geekgame-2026");
  await expect(
    page.getByRole("heading", { name: "第六届北京大学信息安全综合能力竞赛" }),
  ).toBeVisible();
  await expect(page.getByText("第二阶段 · 人机协同智能渗透")).toBeVisible();
  await expect(page.locator('.portal-header a[href^="/match/"]')).toHaveCount(
    0,
  );
});

test("event article and competition dropdown fit both languages at every viewport", async ({
  page,
}) => {
  for (const width of [320, 768, 1366]) {
    await page.setViewportSize({ width, height: 900 });
    for (const prefix of ["", "/en"]) {
      await page.goto(prefix + "/competitions/geekgame-2026");
      const popover = page.locator(".portal-competition-popover");
      await expect(popover).toBeHidden();
      const header = page.locator(".portal-header");
      const before = await header.boundingBox();
      await page.locator(".portal-competition-menu summary").click();
      await expect(popover).toBeVisible();
      const after = await header.boundingBox();
      expect(after?.height).toBe(before?.height);
      const bounds = await popover.boundingBox();
      expect(bounds!.x).toBeGreaterThanOrEqual(0);
      expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(width);
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth <= innerWidth,
        ),
      ).toBe(true);
      await expect(
        page.locator(".competition-awards-table tbody tr"),
      ).toHaveCount(3);
      await expect(page.locator(".competition-page")).toContainText(
        "1053114117",
      );
      await expect(page.locator(".competition-page")).toContainText(
        "2026.11.22 10:00",
      );
      if (prefix)
        expect(await page.locator(".competition-page").innerText()).not.toMatch(
          /[\u4e00-\u9fff]/,
        );
    }
  }
});
