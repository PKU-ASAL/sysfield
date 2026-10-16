import { expect, test } from "@playwright/test";
import { api, ApiError } from "../src/lib/api";
import { errorMessage, importFailureMessage } from "../src/lib/errors";
import { mock } from "./fixtures";

const cases = [
  [
    "buildcampaign: invalid campaign: window close must be after window open",
    "比赛结束时间须晚于开始时间",
  ],
  ["buildcampaign: team limit reached", "队伍数量已达上限"],
  ["campaign does not accept enrollment", "当前比赛不接受报名"],
  [
    "scenario revision is used by a campaign: private-id",
    "赛题已被比赛引用，无法删除",
  ],
  [
    "scenario is being played or cleanup pending",
    "赛题环境尚未停止或清理完成，无法移除",
  ],
  ["reset: policy does not permit request", "当前不允许重置环境"],
  [
    "reset: request conflicts with current state",
    "当前环境状态无法接受重置申请",
  ],
  ["access: assignment not ready", "环境尚未就绪，暂时无法下载"],
  ["database: secret detail", "操作失败"],
];

for (const [raw, expected] of cases) {
  test(`shared failure shows ${expected}`, async ({ page }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (route) =>
      route.fulfill({ status: 409, json: { error: raw } }),
    );
    await page.goto("/admin/campaigns/new");
    await expect(page.getByText(expected, { exact: true })).toBeVisible();
    await expect(page.getByText(raw, { exact: true })).toHaveCount(0);
  });
}

for (const mode of ["network", "html", "unknown-chinese"] as const) {
  test(`shared failure handles ${mode}`, async ({ page }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (route) =>
      mode === "network"
        ? route.abort()
        : route.fulfill({
            status: mode === "html" ? 502 : 400,
            ...(mode === "html"
              ? { contentType: "text/html", body: "<h1>upstream failure</h1>" }
              : { json: { error: "数据库密码错误：private" } }),
          }),
    );
    await page.goto("/admin/campaigns/new");
    await expect(
      page.getByText(
        mode === "network"
          ? "网络连接失败"
          : mode === "html"
            ? "服务暂不可用"
            : "操作失败",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(page.getByText(/upstream failure|private/)).toHaveCount(0);
  });
}

test("downloads preserve the API reason and reject interrupted responses", async () => {
  const original = globalThis.fetch;
  try {
    globalThis.fetch = async () =>
      new Response(JSON.stringify({ error: "access: assignment not ready" }), {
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

test("batch failures retain row identity without service details", () => {
  expect(importFailureMessage("123: buildcampaign: team limit reached")).toBe(
    "123：队伍数量已达上限",
  );
  expect(importFailureMessage("456: database password=private")).toBe(
    "456：操作失败",
  );
  expect(importFailureMessage("789: campaign does not accept enrollment")).toBe(
    "789：当前比赛不接受报名",
  );
  expect(errorMessage(new Error("private internals"))).toBe("操作失败");
  expect(errorMessage(new ApiError(503, "private internals"))).toBe(
    "服务暂不可用",
  );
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
  await page.goto("/admin");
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
    globalThis.fetch = async () =>
      new Response(JSON.stringify({ error: "session missing" }), {
        status: 401,
      });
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
        error:
          "buildcampaign: invalid campaign: window close must be after window open",
      },
    }),
  );
  await page.goto("/admin/campaigns/new");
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
            json: { error: "access: assignment not ready" },
          }),
    );
    await page.goto("/campaigns/l1/challenges/a1");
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
    error: "scenario is being played",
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
