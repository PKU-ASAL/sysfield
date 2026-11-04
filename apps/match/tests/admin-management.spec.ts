import { test, expect, type Page } from "@playwright/test";
import { mock } from "./fixtures";

async function mockSuperAdmin(page: Page, mode = "oidc") {
  await mock(page);
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode,
        user: {
          id: "root",
          student_id: "root",
          name: "管理员",
          role: "super_admin",
        },
        csrf_token: "csrf-fixture",
        memberships: [],
        selected: null,
      },
    }),
  );
}

test("super administrator can invite and revoke an administrator", async ({
  page,
}) => {
  await mockSuperAdmin(page);
  let status: string | undefined;
  await page.route("**/v1/platform/admins", (route) => {
    if (route.request().method() === "POST") {
      expect(route.request().postDataJSON()).toEqual({
        student_id: "student-1",
      });
      status = "pending";
      return route.fulfill({
        status: 201,
        json: { student_id: "student-1", status },
      });
    }
    return route.fulfill({
      json: {
        admins: status
          ? [
              {
                student_id: "student-1",
                status,
                created_at: "2026-01-01T00:00:00Z",
              },
            ]
          : [],
      },
    });
  });
  await page.route("**/v1/platform/admins/student-1", (route) => {
    expect(route.request().method()).toBe("DELETE");
    status = "revoked";
    return route.fulfill({ status: 204 });
  });
  await page.goto("/match/admin/users");
  await expect(page.getByText("暂无管理员邀请", { exact: true })).toBeVisible();
  await page
    .locator("form")
    .getByLabel("学号", { exact: true })
    .fill("  student-1  ");
  await page.getByRole("button", { name: "邀请", exact: true }).click();
  await expect(
    page.locator("form").getByLabel("学号", { exact: true }),
  ).toHaveValue("");
  const row = page.getByRole("row").filter({ hasText: "student-1" });
  await expect(row.getByText("待接受", { exact: true })).toBeVisible();
  await row.getByRole("button", { name: "撤销", exact: true }).click();
  await expect(row.getByText("已撤销", { exact: true })).toBeVisible();
  await expect(
    row.getByRole("button", { name: "撤销", exact: true }),
  ).toBeDisabled();
});

test("failed administrator invitation preserves input and allows retry", async ({
  page,
}) => {
  await mockSuperAdmin(page);
  await page.route("**/v1/platform/admins", (route) =>
    route.request().method() === "POST"
      ? route.fulfill({ status: 500, json: { error: "服务暂不可用" } })
      : route.fulfill({ json: { admins: [] } }),
  );
  await page.goto("/match/admin/users");
  await page
    .locator("form")
    .getByLabel("学号", { exact: true })
    .fill("student-1");
  await page.getByRole("button", { name: "邀请", exact: true }).click();
  await expect(page.getByText("服务暂不可用", { exact: true })).toBeVisible();
  await expect(
    page.locator("form").getByLabel("学号", { exact: true }),
  ).toHaveValue("student-1");
  await expect(
    page.getByRole("button", { name: "邀请", exact: true }),
  ).toBeEnabled();
});

test("local administrator cannot open the invitation workflow", async ({
  page,
}) => {
  await mockSuperAdmin(page, "local");
  const requests: string[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/v1/platform/admins"))
      requests.push(request.url());
  });
  await page.goto("/match/admin/users");
  await expect(
    page.getByRole("button", { name: "生成注册邀请码", exact: true }),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "邀请", exact: true }),
  ).toHaveCount(0);
  expect(requests).toEqual([]);
});

test("administrator approves a pending contestant", async ({ page }) => {
  await mock(page);
  let status = "pending";
  await page.route("**/v1/platform/users", (route) =>
    route.fulfill({
      json: {
        users: [
          {
            id: "00000000-0000-0000-0000-000000000001",
            student_id: "student-1",
            name: "测试用户",
            email: "",
            role: "contestant",
            status,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/platform/users/*/status", (route) => {
    expect(route.request().method()).toBe("PATCH");
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(route.request().postDataJSON()).toEqual({ status: "approved" });
    status = "approved";
    return route.fulfill({ status: 204 });
  });
  await page.goto("/match/admin/users");
  const row = page.getByRole("row").filter({ hasText: "测试用户" });
  await expect(row.getByText("待审批")).toBeVisible();
  await row.getByRole("button", { name: "批准" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认", exact: true })
    .click();
  await expect(row.getByText("已批准")).toBeVisible();
  await expect(page.getByText("邀请管理员", { exact: true })).toHaveCount(0);
});

test("registration invitation has copy and one-time guidance, suspension needs confirmation", async ({
  page,
}) => {
  await mockSuperAdmin(page);
  await page.route("**/v1/platform/registration-invitations", (r) =>
    r.fulfill({
      json: {
        invitation: "example-invite",
        expires_at: "2099-01-01T00:00:00Z",
      },
    }),
  );
  await page.route("**/v1/platform/users", (r) =>
    r.fulfill({
      json: {
        users: [
          {
            id: "user-1",
            name: "测试选手",
            role: "contestant",
            status: "approved",
          },
        ],
      },
    }),
  );
  let mutations = 0;
  await page.route("**/v1/platform/users/user-1/status", (r) => {
    mutations++;
    return r.fulfill({ json: {} });
  });
  await page.goto("/match/admin/users");
  await page.getByRole("button", { name: "生成注册邀请码" }).click();
  await expect(
    page.getByRole("button", { name: "复制注册邀请码" }),
  ).toBeVisible();
  await expect(
    page.getByText(/刷新或离开页面后无法重新查看原文/),
  ).toBeVisible();
  await page.getByRole("button", { name: "暂停", exact: true }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("测试选手");
  await expect(dialog).toContainText("已批准 → 已暂停");
  expect(mutations).toBe(0);
  await dialog.getByRole("button", { name: "取消" }).click();
  expect(mutations).toBe(0);
});
