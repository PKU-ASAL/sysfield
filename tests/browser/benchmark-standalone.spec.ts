import { test, expect } from "@playwright/test";

test("independent benchmark has localized navigation, theme and no auth dependency", async ({
  page,
}) => {
  const errors: string[] = [];
  const privateRequests: string[] = [];
  page.on("pageerror", (error) => errors.push(error.message));
  page.on("request", (request) => {
    if (/\/(auth|v1)\//.test(request.url()))
      privateRequests.push(request.url());
  });
  await page.emulateMedia({ colorScheme: "dark" });
  await page.goto("/benchmark/");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Agent 能力评测",
  );
  await expect(page.getByRole("status")).toHaveText("待更新评测结果");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "dark");
  await page.getByLabel("颜色主题").click();
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await page.getByRole("link", { name: "Switch to English" }).click();
  await expect(page).toHaveURL("/en/benchmark/");
  await expect(page.locator("html")).toHaveAttribute("lang", "en");
  await expect(page.locator("html")).toHaveAttribute("data-theme", "light");
  await expect(page.getByRole("heading", { level: 1 })).toHaveText(
    "Agent benchmark",
  );
  await page.reload();
  await page.getByRole("button", { name: "Pareto", exact: true }).click();
  await expect(page.locator("figcaption")).toBeVisible();
  await page
    .getByRole("link", { name: "Projects", exact: true })
    .first()
    .click();
  await expect(page).toHaveURL("/en/project");
  expect(privateRequests).toEqual([]);
  expect(errors).toEqual([]);
});

test("independent benchmark preserves redirects and does not serve HTML for missing assets", async ({
  request,
}) => {
  const redirect = await request.get("/en/benchmark?x=1", { maxRedirects: 0 });
  expect(redirect.headers().location).toBe("/en/benchmark/?x=1");
  for (const path of [
    "/benchmark/assets/missing.js",
    "/benchmark/not-a-page",
    "/en/benchmark/not-a-page",
  ])
    expect((await request.get(path)).status()).toBe(404);
});
