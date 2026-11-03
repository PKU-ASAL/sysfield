import { expect, test } from "@playwright/test";
import { api, ApiError } from "../src/lib/api";
import { errorMessage } from "../src/lib/errors";
import { mock } from "./fixtures";

for (const message of [
  "比赛结束时间须晚于开始时间",
  "队伍数量已达上限",
  "比赛报名已结束",
  "赛题已被比赛引用，无法删除",
  "环境尚未就绪，暂时无法下载",
]) {
  test(`shared failure displays the server message: ${message}`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (route) =>
      route.fulfill({ status: 409, json: { error: message } }),
    );
    await page.goto("/match/admin/campaigns/new");
    await expect(page.getByText(message, { exact: true })).toBeVisible();
  });
}
for (const mode of ["network", "html"] as const) {
  test(`shared failure handles ${mode}`, async ({ page }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (route) =>
      mode === "network"
        ? route.abort()
        : route.fulfill({
            status: 502,
            contentType: "text/html",
            body: "<h1>upstream failure</h1>",
          }),
    );
    await page.goto("/match/admin/campaigns/new");
    await expect(
      page.getByText(mode === "network" ? "网络连接失败" : "服务暂不可用", {
        exact: true,
      }),
    ).toBeVisible();
    await expect(page.getByText("upstream failure")).toHaveCount(0);
  });
}

test("downloads preserve the API reason and reject interrupted responses", async () => {
  const original = globalThis.fetch;
  try {
    globalThis.fetch = async () =>
      new Response(JSON.stringify({ error: "环境尚未就绪，暂时无法下载" }), {
        status: 500,
      });
    await expect(api.getRaw("/v1/assignments/a1/package")).rejects.toThrow(
      "环境尚未就绪，暂时无法下载",
    );
    globalThis.fetch = async () =>
      new Response("upstream private details", { status: 503 });
    await expect(api.getRaw("/download")).rejects.toThrow("服务暂不可用");
    globalThis.fetch = async () => {
      throw new TypeError("Failed to fetch");
    };
    await expect(api.getRaw("/download")).rejects.toThrow("网络连接失败");
    await expect(api.get("/v1/scenarios")).rejects.toThrow("网络连接失败");
  } finally {
    globalThis.fetch = original;
  }
});

test("unexpected browser errors keep a generic fallback", () => {
  expect(errorMessage(new Error("private internals"))).toBe("操作失败");
  expect(errorMessage(new ApiError(503, ""))).toBe("服务暂不可用");
});

test("wrong current password keeps the dialog and session", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: { id: "admin", name: "admin", role: "super_admin" },
        csrf_token: "csrf-fixture",
        memberships: [],
      },
    }),
  );
  await page.route("**/auth/local/password", (route) =>
    route.fulfill({ status: 400, json: { error: "当前密码不正确" } }),
  );
  await page.goto("/match/admin");
  await page.evaluate(() => {
    (window as unknown as { expired: number }).expired = 0;
    window.addEventListener(
      "cyberfield:session-expired",
      () => (window as unknown as { expired: number }).expired++,
    );
  });
  await page.getByRole("button", { name: "修改密码" }).click();
  await page.getByLabel("当前密码").fill("wrong-password");
  await page.getByLabel("新密码").fill("replacement-password");
  await page.getByRole("button", { name: "确认修改" }).click();
  await expect(page.getByText("当前密码不正确", { exact: true })).toBeVisible();
  expect(
    await page.evaluate(
      () => (window as unknown as { expired: number }).expired,
    ),
  ).toBe(0);
  await expect(page.getByText("登录已过期，请重新登录")).toHaveCount(0);
});

test("expired session still triggers session refresh for normal and download requests", async () => {
  const originalFetch = globalThis.fetch;
  const originalWindow = globalThis.window;
  const events: string[] = [];
  globalThis.window = {
    dispatchEvent: (event: Event) => {
      events.push(event.type);
      return true;
    },
  } as Window & typeof globalThis;
  try {
    globalThis.fetch = async (path) =>
      new Response(
        JSON.stringify({
          error:
            path === "/auth/local/login"
              ? "用户名或密码无效"
              : "登录已过期，请重新登录",
        }),
        {
          status: 401,
        },
      );
    await expect(api.get("/v1/scenarios")).rejects.toThrow(
      "登录已过期，请重新登录",
    );
    await expect(api.getRaw("/download")).rejects.toThrow(
      "登录已过期，请重新登录",
    );
    await expect(api.post("/auth/local/login", {})).rejects.toThrow(
      "用户名或密码无效",
    );
    expect(events).toEqual([
      "cyberfield:session-expired",
      "cyberfield:session-expired",
    ]);
  } finally {
    globalThis.fetch = originalFetch;
    globalThis.window = originalWindow;
  }
});

test("campaign form notification shows the time constraint without API text", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns", (route) =>
    route.fulfill({
      status: 400,
      json: {
        error: "比赛结束时间须晚于开始时间",
      },
    }),
  );
  await page.goto("/match/admin/campaigns/new");
  await page.getByLabel("名称", { exact: true }).fill("测试比赛");
  await page.getByLabel("开赛时间", { exact: true }).fill("2026-10-16T12:00");
  await page.getByLabel("结束时间", { exact: true }).fill("2026-10-15T12:00");
  await page.getByRole("checkbox").first().check();
  await page.getByRole("button", { name: "建赛", exact: true }).click();
  await expect(
    page.getByText("比赛结束时间须晚于开始时间", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/buildcampaign:/)).toHaveCount(0);
});

for (const mode of ["not-ready", "network"] as const) {
  test(`contestant package download shows ${mode} failure`, async ({
    page,
  }) => {
    await mock(page, "contestant");
    await page.route("**/v1/contestant/assignments/a1/package", (route) =>
      mode === "network"
        ? route.abort()
        : route.fulfill({
            status: 500,
            json: { error: "环境尚未就绪，暂时无法下载" },
          }),
    );
    await page.goto("/match/campaigns/l1/challenges/a1");
    await page
      .getByRole("button", { name: "下载 AGENTS.md", exact: true })
      .click();
    await expect(
      page.getByText(
        mode === "network" ? "网络连接失败" : "环境尚未就绪，暂时无法下载",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(
      page.getByText(/assignment not ready|NetworkError/),
    ).toHaveCount(0);
  });
}

test("scenario change errors retain blockers and PUT support with translated messages", async () => {
  const original = globalThis.fetch;
  const payload = {
    error: "赛题环境尚未停止或清理完成，无法移除",
    blockers: [{ match_id: "m1", assignment_id: "a1" }],
  };
  let sent: RequestInit | undefined;
  try {
    globalThis.fetch = async (_path, init) => {
      sent = init;
      return new Response(JSON.stringify(payload), { status: 409 });
    };
    const error = await api
      .put("/v1/campaigns/l1/scenarios", { expected_version: 1 })
      .catch((cause: unknown) => cause);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).details).toEqual(payload);
    expect(errorMessage(error)).toBe("赛题环境尚未停止或清理完成，无法移除");
    expect(sent?.method).toBe("PUT");
    expect(JSON.parse(sent?.body as string)).toEqual({ expected_version: 1 });
  } finally {
    globalThis.fetch = original;
  }
});
