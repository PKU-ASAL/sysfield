import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
const user = {
  id: "user-1",
  student_id: "student-1",
  name: "测试同学",
  role: "contestant",
};
const membership = {
  campaign_id: "l1",
  campaign_name: "春季比赛",
  team_id: "t1",
  team_name: "第一队",
  state: "open",
};

test("local administrator signs in without an OIDC link", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, mode: "local", user: null } }),
  );
  await page.route("**/auth/local/login", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      username: "admin",
      password: "secret",
    });
    await route.fulfill({ status: 401, json: { error: "用户名或密码无效" } });
  });
  await page.goto("/auth/continue");
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toHaveCount(0);
  await page.getByLabel("管理员用户名").fill("admin");
  await page.getByLabel("管理员密码").fill("secret");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByText("用户名或密码无效")).toBeVisible();
});

test("local administrator login enters dashboard", async ({ page }) => {
  await mock(page);
  let signedIn = false;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: signedIn
          ? { id: "local-user-id", name: "admin", role: "super_admin" }
          : null,
        csrf_token: "csrf-fixture",
        memberships: [],
      },
    }),
  );
  await page.route("**/auth/local/login", async (route) => {
    signedIn = true;
    await route.fulfill({ json: { redirect: "/admin" } });
  });
  await page.goto("/auth/continue");
  await page.getByLabel("管理员用户名").fill("admin");
  await page.getByLabel("管理员密码").fill("correct-password");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page).toHaveURL("/admin");
  await expect(
    page.getByRole("heading", { name: "平台概况", exact: true }),
  ).toBeVisible();
});

test("local administrator changes password and leaves the old session", async ({
  page,
}) => {
  await mock(page);
  let changed = false;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: changed
          ? null
          : { id: "local-user-id", name: "admin", role: "super_admin" },
        csrf_token: "csrf-fixture",
        memberships: [],
      },
    }),
  );
  await page.route("**/auth/local/password", async (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(route.request().postDataJSON()).toEqual({
      current_password: "old-password",
      new_password: "replacement-password",
    });
    changed = true;
    await route.fulfill({ status: 204 });
  });
  await page.goto("/admin");
  await page.getByRole("button", { name: "修改密码" }).click();
  await page.getByLabel("当前密码").fill("old-password");
  await page.getByLabel("新密码").fill("replacement-password");
  await page.getByRole("button", { name: "确认修改" }).click();
  await expect(page).toHaveURL(/\/auth\/continue/);
});

test("login exposes UAAA link and keeps deep link", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/?campaign=l1");
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toHaveAttribute("href", "/auth/oauth/login?return_to=%2F%3Fcampaign%3Dl1");
});
test("OAuth failure has explicit retry", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/auth/continue?error=expired");
  await expect(
    page.getByText("登录请求已过期或已被使用，请重新登录。"),
  ).toBeVisible();
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toBeVisible();
});
test("multiple memberships offer selection and send CSRF before first action", async ({
  page,
}) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user,
        memberships: [
          membership,
          { ...membership, campaign_id: "l2", campaign_name: "夏季比赛" },
        ],
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.route("**/auth/select", async (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(route.request().postDataJSON().campaign_id).toBe("l2");
    await route.fulfill({ status: 403, json: { error: "测试：无权加入" } });
  });
  await page.goto("/auth/continue");
  await page.getByRole("button", { name: "夏季比赛 · 第一队" }).click();
  await expect(page.getByText("测试：无权加入")).toBeVisible();
});
test("single membership automatic selection includes CSRF token", async ({
  page,
}) => {
  let selected = false;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user,
        memberships: [membership],
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.route("**/auth/select", async (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    selected = true;
    await route.fulfill({ status: 403, json: { error: "测试拒绝" } });
  });
  await page.goto("/auth/continue");
  await expect.poll(() => selected).toBe(true);
  await expect(page.getByText("测试拒绝")).toBeVisible();
});
test("new user joins through code and receives inline error", async ({
  page,
}) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user,
        memberships: [],
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.route("**/auth/oauth/join", async (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(route.request().postDataJSON().access_code).toBe("wrong-code");
    await route.fulfill({
      status: 400,
      json: { error: "比赛码无效或比赛已结束" },
    });
  });
  await page.goto("/auth/continue");
  await page.getByLabel("比赛码").fill("wrong-code");
  await page.getByRole("button", { name: "加入比赛", exact: true }).click();
  await expect(page.getByText("比赛码无效或比赛已结束")).toBeVisible();
});
test("OAuth administrator enters dashboard without legacy token", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user: { ...user, role: "super_admin" },
        memberships: [],
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({ json: { campaigns: [] } }),
  );
  await page.goto("/auth/continue");
  await expect(page).toHaveURL("/admin");
  await expect(
    page.getByRole("heading", { name: "平台概况", exact: true }),
  ).toBeVisible();
  expect(
    await page.evaluate(() => localStorage.getItem("cyberfield_admin_token")),
  ).toBeNull();
});

test("expired OAuth session can logout without reloading", async ({ page }) => {
  let expired = false;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: expired
        ? { enabled: true, user: null }
        : {
            enabled: true,
            user: { ...user, role: "admin" },
            memberships: [],
            csrf_token: "csrf-fixture",
          },
    }),
  );
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({ json: { campaigns: [] } }),
  );
  await page.route("**/auth/logout", (route) => {
    expired = true;
    return route.fulfill({ status: 401, json: { error: "expired" } });
  });
  await page.goto("/admin");
  await page.getByRole("button", { name: "退出登录", exact: true }).click();
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toBeVisible();
});
test("existing OAuth session can follow another campaign invitation", async ({
  page,
}) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user,
        memberships: [membership],
        selected: membership,
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.goto("/?campaign=l2");
  await expect(page).toHaveURL(/\/auth\/continue\?/);
  await expect(
    page.getByText("你尚未加入链接中的比赛，请输入该比赛的准入码。"),
  ).toBeVisible();
  await expect(page.getByLabel("比赛码")).toBeVisible();
});

test("automatic membership selection does not repeat on session refresh and remains manually retryable", async ({
  page,
}) => {
  let sessionReads = 0;
  let selections = 0;
  await page.route("**/auth/session", (route) => {
    sessionReads++;
    return route.fulfill({
      json: {
        enabled: true,
        user: { ...user, name: `测试同学 ${sessionReads}` },
        memberships: [{ ...membership }],
        csrf_token: "csrf-fixture",
      },
    });
  });
  await page.route("**/auth/select", (route) => {
    selections++;
    expect(route.request().postDataJSON()).toEqual({
      campaign_id: "l1",
      team_id: "t1",
    });
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    return route.fulfill({ status: 403, json: { error: "选择失败，请重试" } });
  });
  await page.goto("/auth/continue");
  await expect(
    page.getByText("选择失败，请重试", { exact: true }),
  ).toBeVisible();
  expect(selections).toBe(1);

  const refreshed = sessionReads + 1;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(
    page.getByText(`你好，测试同学 ${refreshed}`, { exact: true }),
  ).toBeVisible();
  // A new session object and ordinary local state updates must not auto-select again.
  await page.getByLabel("比赛码", { exact: true }).fill("example-code");
  await expect(
    page.getByText("选择失败，请重试", { exact: true }),
  ).toBeVisible();
  expect(selections).toBe(1);

  await page
    .getByRole("button", { name: "春季比赛 · 第一队", exact: true })
    .click();
  await expect.poll(() => selections).toBe(2);
  await expect(
    page.getByText("选择失败，请重试", { exact: true }),
  ).toBeVisible();
});

test("explicit membership chooser suppresses automatic selection for a single membership", async ({
  page,
}) => {
  let selections = 0;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        user,
        memberships: [membership],
        csrf_token: "csrf-fixture",
      },
    }),
  );
  await page.route("**/auth/select", (route) => {
    selections++;
    return route.fulfill({ status: 403, json: { error: "手动选择已受理" } });
  });
  await page.goto("/auth/continue?choose=1");
  const enter = page.getByRole("button", {
    name: "春季比赛 · 第一队",
    exact: true,
  });
  await expect(enter).toBeEnabled();
  expect(selections).toBe(0);
  await enter.click();
  await expect(page.getByText("手动选择已受理", { exact: true })).toBeVisible();
  expect(selections).toBe(1);
});
