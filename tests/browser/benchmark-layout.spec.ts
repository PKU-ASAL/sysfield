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
