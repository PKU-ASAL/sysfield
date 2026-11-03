import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
const user = {
  id: "user-1",
  student_id: "student-1",
  name: "测试同学",
  role: "contestant",
  status: "approved",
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
  await page.goto("/match/auth/continue");
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toHaveCount(0);
  await page.getByLabel("用户名", { exact: true }).fill("admin");
  await page.getByLabel("密码", { exact: true }).fill("secret");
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
    await route.fulfill({ json: { redirect: "/match/admin" } });
  });
  await page.goto("/match/auth/continue");
  await page.getByLabel("用户名", { exact: true }).fill("admin");
  await page.getByLabel("密码", { exact: true }).fill("correct-password");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page).toHaveURL("/match/admin");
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
  await page.goto("/match/admin");
  await page.getByRole("button", { name: "修改密码" }).click();
  await page.getByLabel("当前密码").fill("old-password");
  await page.getByLabel("新密码").fill("replacement-password");
  await page.getByRole("button", { name: "确认修改" }).click();
  await expect(page).toHaveURL(/\/auth\/continue/);
});

test("late session response cannot replace the current CSRF token", async ({
  page,
}) => {
  await mock(page);
  let requests = 0;
  let releaseOld!: () => void;
  const oldResponse = new Promise<void>((resolve) => {
    releaseOld = resolve;
  });
  let oldFinished = false;
  await page.route("**/auth/session", async (route) => {
    const request = ++requests;
    if (request === 1) await oldResponse;
    await route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: { id: "admin-id", name: "admin", role: "super_admin" },
        csrf_token: request === 1 ? "old-csrf" : "current-csrf",
        memberships: [],
      },
    });
    if (request === 1) oldFinished = true;
  });
  await page.route("**/auth/local/password", async (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("current-csrf");
    await route.fulfill({ status: 204 });
  });

  await page.goto("/match/admin");
  await expect.poll(() => requests).toBe(1);
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(page.getByRole("heading", { name: "平台概况" })).toBeVisible();
  releaseOld();
  await expect.poll(() => oldFinished).toBe(true);
  await page.getByRole("button", { name: "修改密码" }).click();
  await page.getByLabel("当前密码").fill("old-password");
  await page.getByLabel("新密码").fill("replacement-password");
  await page.getByRole("button", { name: "确认修改" }).click();
});

test("login exposes UAAA link and keeps deep link", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/match/?campaign=l1");
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toHaveAttribute("href", "/auth/oauth/login?return_to=%2F%3Fcampaign%3Dl1");
});
test("OAuth failure has explicit retry", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.goto("/match/auth/continue?error=expired");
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
    await route.fulfill({ status: 403, json: { error: "没有访问权限" } });
  });
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "l1",
            name: "春季比赛",
            state: "open",
            joined: true,
            assignment_count: 2,
          },
          {
            id: "l2",
            name: "夏季比赛",
            state: "open",
            joined: true,
            assignment_count: 2,
          },
        ],
      },
    }),
  );
  await page.goto("/match/auth/continue");
  await page
    .getByText("夏季比赛")
    .locator("..")
    .locator("..")
    .getByRole("button", { name: "进入" })
    .click();
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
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
    await route.fulfill({ status: 403, json: { error: "没有访问权限" } });
  });
  await page.goto("/match/auth/continue");
  await expect.poll(() => selected).toBe(true);
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
});
test("approved user sees available campaign and receives inline join error", async ({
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
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "l1",
            name: "春季比赛",
            state: "open",
            joined: false,
            assignment_count: 0,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/join", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      access_code: "test-campaign-code",
    });
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    await route.fulfill({
      status: 409,
      json: { error: "比赛已满" },
    });
  });
  await page.goto("/match/auth/continue");
  await expect(
    page.getByRole("button", { name: "加入", exact: true }),
  ).toBeDisabled();
  const code = page.getByLabel("比赛码", { exact: true });
  await code.fill("  test-campaign-code  ");
  await expect(code).toHaveAttribute("type", "password");
  await page.getByRole("button", { name: "显示比赛码", exact: true }).click();
  await expect(code).toHaveAttribute("type", "text");
  await expect(code).toHaveValue("  test-campaign-code  ");
  await page.getByRole("button", { name: "隐藏比赛码", exact: true }).click();
  await expect(code).toHaveAttribute("type", "password");
  await page.getByRole("button", { name: "加入", exact: true }).click();
  await expect(page.getByText("比赛已满")).toBeVisible();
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
  await page.goto("/match/auth/continue");
  await expect(page).toHaveURL("/match/admin");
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
    return route.fulfill({
      status: 401,
      json: { error: "登录已过期，请重新登录" },
    });
  });
  await page.goto("/match/admin");
  await page.getByRole("button", { name: "退出登录", exact: true }).click();
  await expect(
    page.getByRole("link", { name: "重新统一认证登录" }),
  ).toBeVisible();
});
test("existing OAuth session sees another available campaign", async ({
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
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "l1",
            name: "春季比赛",
            state: "open",
            joined: true,
            assignment_count: 2,
          },
          {
            id: "l2",
            name: "夏季比赛",
            state: "committed",
            joined: false,
            assignment_count: 0,
          },
        ],
      },
    }),
  );
  await page.goto("/match/?campaign=l2");
  await expect(page).toHaveURL(/\/auth\/continue\?/);
  await expect(page.getByText("夏季比赛")).toBeVisible();
  await expect(
    page.getByRole("button", { name: "加入", exact: true }),
  ).toBeVisible();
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
    return route.fulfill({ status: 403, json: { error: "没有访问权限" } });
  });
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "l1",
            name: "春季比赛",
            state: "open",
            joined: true,
            assignment_count: 2,
          },
        ],
      },
    }),
  );
  await page.goto("/match/auth/continue");
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
  expect(selections).toBe(1);

  const refreshed = sessionReads + 1;
  await page.evaluate(() => window.dispatchEvent(new Event("focus")));
  await expect(
    page.getByText(`你好，测试同学 ${refreshed}`, { exact: true }),
  ).toBeVisible();
  // A new session object and ordinary local state updates must not auto-select again.
  await expect(page.getByText("春季比赛")).toBeVisible();
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
  expect(selections).toBe(1);

  await page.getByRole("button", { name: "进入", exact: true }).click();
  await expect.poll(() => selections).toBe(2);
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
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
    return route.fulfill({ status: 403, json: { error: "没有访问权限" } });
  });
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "l1",
            name: "春季比赛",
            state: "open",
            joined: true,
            assignment_count: 2,
          },
        ],
      },
    }),
  );
  await page.goto("/match/auth/continue?choose=1");
  const enter = page.getByRole("button", { name: "进入", exact: true });
  await expect(enter).toBeEnabled();
  expect(selections).toBe(0);
  await enter.click();
  await expect(page.getByText("没有访问权限", { exact: true })).toBeVisible();
  expect(selections).toBe(1);
});

test("password registration distinguishes platform invitation from campaign code", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, mode: "oidc", user: null } }),
  );
  await page.route("**/auth/local/register", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      username: "player",
      password: "long-test-password-123",
      invitation: "test-only-invitation",
    });
    await route.fulfill({ status: 201, json: { status: "approved" } });
  });
  await page.goto("/match/auth/continue");
  await page.getByRole("button", { name: "注册新账号", exact: true }).click();
  await page.getByLabel("用户名", { exact: true }).fill("player");
  await page.getByLabel("密码", { exact: true }).fill("long-test-password-123");
  await page
    .getByLabel("平台注册邀请码（可选）", { exact: true })
    .fill("test-only-invitation");
  await page.getByRole("button", { name: "注册账号", exact: true }).click();
  await expect(page.getByRole("status")).toHaveText(
    "注册成功，账号已批准，请登录。",
  );
  await expect(page.getByLabel("密码", { exact: true })).toHaveValue("");
});

test("adversarial participant waits without automatic environment selection", async ({
  page,
}) => {
  await mock(page);
  let selections = 0;
  await page.route("**/auth/select", (route) => {
    selections++;
    return route.fulfill({
      status: 500,
      json: { error: "unexpected selection" },
    });
  });
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: {
          id: "player",
          name: "Player",
          role: "contestant",
          status: "approved",
        },
        memberships: [
          {
            campaign_id: "duel",
            campaign_name: "对抗比赛",
            team_id: "internal",
            team_name: "Player",
            state: "open",
            waiting_for_pairing: true,
          },
        ],
        csrf_token: "csrf",
      },
    }),
  );
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({
      json: {
        campaigns: [
          {
            id: "duel",
            name: "对抗比赛",
            state: "open",
            joined: true,
            assignment_count: 0,
            mode: "adversarial",
            waiting_for_pairing: true,
          },
        ],
      },
    }),
  );
  await page.goto("/match/auth/continue");
  await expect(
    page.getByRole("button", { name: "等待配对", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText("已报名，等待管理员配对", { exact: true }),
  ).toBeVisible();
  expect(selections).toBe(0);
});
