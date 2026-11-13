import { test, expect } from "@playwright/test";

for (const mode of ["local", "oidc"]) {
  test(`${mode}: disabled self registration preserves login and team activation entry`, async ({
    page,
  }) => {
    await page.route("**/auth/session", (r) =>
      r.fulfill({
        json: {
          enabled: true,
          mode,
          user: null,
          local_registration_enabled: false,
        },
      }),
    );
    await page.goto("/auth/continue");
    await expect(page.getByRole("button", { name: "注册新账号" })).toHaveCount(
      0,
    );
    await expect(
      page.getByText("当前未开放自助注册，请联系管理员或使用队伍邀请激活。", {
        exact: true,
      }),
    ).toBeVisible();
    await expect(page.getByLabel("用户名", { exact: true })).toBeVisible();
    await expect(
      page.getByRole("button", { name: "登录", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("button", { name: "使用队伍 Token 登录", exact: true }),
    ).toBeVisible();
  });
}

test("registration policy refresh hides a previously open registration form", async ({
  page,
}) => {
  let enabled = true;
  let registrations = 0;
  await page.route("**/auth/session", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: null,
        local_registration_enabled: enabled,
      },
    }),
  );
  await page.route("**/auth/local/register", (r) => {
    registrations++;
    return r.fulfill({ json: { status: "pending" } });
  });
  await page.goto("/auth/continue");
  await page.getByRole("button", { name: "注册新账号" }).click();
  await expect(
    page.getByRole("button", { name: "注册账号", exact: true }),
  ).toBeVisible();
  enabled = false;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(
    page.getByRole("button", { name: "注册账号", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "登录", exact: true }),
  ).toBeVisible();
  expect(registrations).toBe(0);
});
