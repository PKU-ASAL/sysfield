import { test, expect } from "@playwright/test";
test("public sites do not request auth and share cross-application navigation", async ({
  page,
}) => {
  const requests: string[] = [];
  page.on("request", (r) => {
    if (/\/(auth|v1)\//.test(r.url())) requests.push(r.url());
  });
  for (const url of ["/", "/product", "/about", "/benchmark/"]) {
    await page.goto(url);
    await expect(page.locator("h1")).toBeVisible();
  }
  expect(requests).toEqual([]);
  await page
    .getByRole("navigation", { name: "网站导航" })
    .getByRole("link", { name: "比赛", exact: true })
    .click();
  await expect(page).toHaveURL(/\/match\//);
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
