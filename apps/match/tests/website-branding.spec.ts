import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("match migrates the old theme preference once without using old authentication", async ({
  page,
}) => {
  await mock(page);
  await page.addInitScript(() => {
    if (!localStorage.getItem("sysfield_match_theme"))
      localStorage.setItem("cyberfield_theme", "light");
  });
  await page.goto("/match/admin/campaigns");
  await expect(page.locator("html")).not.toHaveClass(/dark/);
  expect(
    await page.evaluate(() => localStorage.getItem("sysfield_match_theme")),
  ).toBe("light");
  expect(
    await page.evaluate(() => localStorage.getItem("cyberfield_theme")),
  ).toBeNull();
});
