import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

for (const mode of ["register", "change"] as const) {
  test(`${mode} validates password UTF-8 byte boundaries`, async ({ page }) => {
    await mock(page);
    await page.route("**/auth/session", (route) =>
      route.fulfill({
        json: {
          enabled: true,
          local_registration_enabled: true,
          mode: "local",
          csrf_token: "csrf-fixture",
          memberships: [],
          user:
            mode === "register"
              ? null
              : { id: "local-user-id", name: "admin", role: "super_admin" },
        },
      }),
    );
    const submitted: string[] = [];
    const endpoint =
      mode === "register" ? "/auth/local/register" : "/auth/local/password";
    await page.route(`**${endpoint}`, (route) => {
      const data = route.request().postDataJSON();
      submitted.push(mode === "register" ? data.password : data.new_password);
      // Keep the form open to exercise corrections and every boundary.
      return route.fulfill({ status: 400, json: { error: "测试请求已收到" } });
    });
    await page.goto(mode === "register" ? "/auth/continue" : "/admin");
    if (mode === "register") {
      await page.getByRole("button", { name: "注册新账号" }).click();
      await page.getByLabel("用户名", { exact: true }).fill("testuser");
    } else {
      await page.getByRole("button", { name: "修改密码" }).click();
      await page
        .getByLabel("当前密码", { exact: true })
        .fill("old-test-password");
    }
    const input = page.getByLabel(mode === "register" ? "密码" : "新密码", {
      exact: true,
    });
    const submit = page.getByRole("button", {
      name: mode === "register" ? "注册账号" : "确认修改",
      exact: true,
    });
    for (const value of [
      "测".repeat(6),
      "😀".repeat(4),
      "a".repeat(16),
      "测".repeat(341) + "a",
    ]) {
      await input.fill(value);
      const previous = submitted.length;
      await submit.click();
      await expect.poll(() => submitted.length).toBe(previous + 1);
      expect(submitted.at(-1)).toBe(value);
      await expect(
        page.getByText("测试请求已收到", { exact: true }),
      ).toBeVisible();
    }
    for (const value of [
      "测".repeat(5),
      "a".repeat(15),
      "测".repeat(342),
      "a".repeat(1025),
    ]) {
      await input.fill(value);
      const previous = submitted.length;
      await submit.click();
      await expect(
        page.getByText("密码长度须在 16 至 1024 字节之间", { exact: true }),
      ).toBeVisible();
      expect(submitted.length).toBe(previous);
    }
    await input.fill("corrected-test-password");
    const previous = submitted.length;
    await submit.click();
    await expect.poll(() => submitted.length).toBe(previous + 1);
  });
}
