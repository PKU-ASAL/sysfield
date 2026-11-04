import { test, expect } from "@playwright/test";

test("Rank and Pareto preserve panel and footer position", async ({ page }) => {
  for (const width of [390, 768, 1366]) {
    await page.setViewportSize({ width, height: 768 });
    await page.goto("/benchmark/");
    for (const collapse of [false, true]) {
      if (collapse)
        await page
          .getByRole("button", { name: "隐藏筛选", exact: true })
          .click();
      const sizes = [];
      for (const view of ["Rank", "Pareto", "Rank"]) {
        await page.getByRole("button", { name: view, exact: true }).click();
        sizes.push(
          await page.evaluate(() => ({
            height: document
              .querySelector(".evaluation-workspace")!
              .getBoundingClientRect().height,
            footer:
              document.querySelector(".portal-footer")!.getBoundingClientRect()
                .top + scrollY,
          })),
        );
      }
      for (const size of sizes) {
        expect(Math.abs(size.height - sizes[0].height)).toBeLessThan(1);
        expect(Math.abs(size.footer - sizes[0].footer)).toBeLessThan(1);
      }
    }
  }
});

test("benchmark uses the website shell, locale and persistent theme", async ({
  page,
}) => {
  await page.goto("/project");
  await page.getByLabel("颜色主题").click();
  await page.getByLabel("颜色主题").click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByRole("link", { name: "Switch to English" }).click();
  await page
    .getByRole("navigation", { name: "Main navigation" })
    .getByRole("link", { name: "Benchmark", exact: true })
    .click();
  await expect(page).toHaveURL("/en/benchmark/");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await expect(page.locator(".portal-header")).toHaveCount(1);
  await expect(page.locator("iframe")).toHaveCount(0);
  await expect(page.getByRole("status")).toHaveText("Results coming soon");
  for (const category of [
    "Overall",
    "Multi-node topology",
    "Multi-step planning",
    "Defense interaction",
  ]) {
    await page.getByRole("button", { name: category, exact: true }).click();
    for (const view of ["Rank", "Pareto"]) {
      await page.getByRole("button", { name: view, exact: true }).click();
      expect(
        await page.locator(".evaluation-workspace").innerText(),
      ).not.toMatch(/[\u4e00-\u9fff]/);
    }
  }
  await page.getByRole("button", { name: "X axis: cost" }).click();
  await expect(page.locator("figcaption")).toContainText("Cost");
  await page.getByLabel("Search agents or models").fill("Example");
  await expect(page.getByRole("status")).toContainText("Example");
  await page.getByRole("link", { name: "切换为中文" }).click();
  await expect(page).toHaveURL("/benchmark/");
  await expect(page.getByRole("status")).toHaveText("待更新评测结果");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
});

test("benchmark content is static HTML and unknown benchmark paths are not a second SPA", async ({
  browser,
  request,
}) => {
  const context = await browser.newContext({ javaScriptEnabled: false });
  const page = await context.newPage();
  await page.goto("http://127.0.0.1:4188/en/benchmark/");
  await expect(page.locator("h1")).toBeVisible();
  await expect(page.getByRole("table")).toBeVisible();
  await expect(page.getByRole("link", { name: "切换为中文" })).toBeVisible();
  await context.close();
  expect((await request.get("/benchmark/not-a-page")).status()).toBe(404);
});

test("results fill the workspace while preserving the same viewport for both views", async ({
  page,
}) => {
  for (const [width, height] of [
    [1440, 1100],
    [1366, 768],
    [390, 844],
  ]) {
    await page.setViewportSize({ width, height });
    await page.goto("/benchmark/");
    for (const collapsed of [false, true]) {
      if (collapsed)
        await page
          .getByRole("button", { name: "隐藏筛选", exact: true })
          .click();
      const sizes = [];
      for (const view of ["Rank", "Pareto"]) {
        await page.getByRole("button", { name: view, exact: true }).click();
        const geometry = await page.evaluate(() => {
          const main = document.querySelector(".evaluation-main")!;
          const results = document.querySelector(".benchmark-results")!;
          const surface = results.firstElementChild!;
          const mainRect = main.getBoundingClientRect();
          const resultRect = results.getBoundingClientRect();
          const surfaceRect = surface.getBoundingClientRect();
          return {
            bottomGap:
              mainRect.bottom -
              parseFloat(getComputedStyle(main).paddingBottom) -
              resultRect.bottom,
            height: resultRect.height,
            surfaceHeight: surfaceRect.height,
            pageOverflow: document.documentElement.scrollWidth > innerWidth,
          };
        });
        expect(Math.abs(geometry.bottomGap)).toBeLessThan(1);
        expect(Math.abs(geometry.surfaceHeight - geometry.height)).toBeLessThan(
          1,
        );
        expect(geometry.pageOverflow).toBe(false);
        sizes.push(geometry.height);
      }
      expect(Math.abs(sizes[0] - sizes[1])).toBeLessThan(1);
    }
  }
});
