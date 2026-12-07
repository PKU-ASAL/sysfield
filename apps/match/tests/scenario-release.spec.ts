import { expect, test } from "@playwright/test";
import { assignments, campaign, mock } from "./fixtures";
const open = {
  mode: "auto",
  available: true,
  reason: "auto",
  missing_prerequisite_revision_ids: [],
  closing: false,
};
const closed = {
  ...open,
  mode: "force_closed",
  available: false,
  reason: "force_closed",
};

test("locked deep link never loads the scenario or credential controls", async ({
  page,
}) => {
  await mock(page, "contestant");
  let reads = 0;
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], release: closed }],
      },
    }),
  );
  await page.route("**/v1/contestant/assignments/*/scenario", (route) => {
    reads++;
    return route.fulfill({ json: { task_low: "must not load" } });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("管理员已统一关闭此赛题")).toBeVisible();
  await expect(page.getByRole("button", { name: "创建凭据" })).toHaveCount(0);
  expect(reads).toBe(0);
});

test("admin batch release uses optimistic version, reason and stable retry key", async ({
  page,
}) => {
  await mock(page);
  const bodies: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/scenario-release", (route) => {
    bodies.push(route.request().postDataJSON());
    return route.fulfill(
      bodies.length === 1
        ? { status: 503, json: { error: "临时失败，请重试" } }
        : {
            status: 202,
            json: { accepted: true, version: 2, assignment_ids: ["a1"] },
          },
    );
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByLabel("选择发布 边界门户").check();
  await page.getByLabel("批量发布模式").selectOption("force_closed");
  await page.getByLabel("发布操作原因").fill("阶段切换");
  await page.getByRole("button", { name: "确认应用到 1 道赛题" }).click();
  await expect(
    page.getByRole("alert").filter({ hasText: "临时失败" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "确认应用到 1 道赛题" }).click();
  await expect.poll(() => bodies.length).toBe(2);
  expect(bodies[0]).toEqual(bodies[1]);
  expect(bodies[0]).toMatchObject({
    expected_version: 1,
    mode: "force_closed",
    reason: "阶段切换",
    revision_ids: ["rev-1"],
  });
});

test("build sends ordered rules atomically with roster", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/scenarios", (r) =>
    r.fulfill({
      json: {
        scenarios: [
          { revision_id: "a", name: "A" },
          { revision_id: "b", name: "B" },
        ],
      },
    }),
  );
  let body:
    | {
        scenarios: {
          revision_id: string;
          release: { prerequisite_revision_ids: string[] };
        }[];
      }
    | undefined;
  await page.route("**/v1/campaigns", (r) => {
    if (r.request().method() === "POST") {
      body = r.request().postDataJSON();
      return r.fulfill({ status: 201, json: { campaign_id: "l1" } });
    }
    return r.fulfill({ json: { campaigns: [campaign] } });
  });
  await page.goto("/admin/campaigns/new");
  await page.getByLabel("名称", { exact: true }).fill("解锁测试");
  await page.getByRole("checkbox", { name: /^A 后端未声明/ }).check();
  await page.getByRole("checkbox", { name: /^B 后端未声明/ }).check();
  await page.getByLabel("B 依赖 A").check();
  await page.getByRole("button", { name: "上移 B" }).click();
  await page.getByRole("button", { name: "建赛", exact: true }).click();
  await expect.poll(() => body?.scenarios.length).toBe(2);
  expect(body?.scenarios.map((s) => s.revision_id)).toEqual(["b", "a"]);
  expect(body?.scenarios[0].release.prerequisite_revision_ids).toEqual(["a"]);
});

test("prestart rule editor sends only contract fields", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, state: "committed" } }),
  );
  let body: { scenarios: unknown[] } | undefined;
  await page.route("**/v1/campaigns/l1/scenario-release-rules", (r) => {
    body = r.request().postDataJSON();
    return r.fulfill({
      status: 202,
      json: { accepted: true, version: 2, assignment_ids: [] },
    });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "编辑顺序与前置关系" }).click();
  await page.getByLabel("订单服务 依赖 边界门户").check();
  await page.getByLabel("发布操作原因").fill("设置第二阶段");
  await page.getByRole("button", { name: "保存顺序与规则" }).click();
  await expect.poll(() => body?.scenarios.length).toBe(2);
  expect(body?.scenarios[1]).toEqual({
    revision_id: "rev-2",
    release: { mode: "auto", prerequisite_revision_ids: ["rev-1"] },
  });
});

test("agent progress refreshes prerequisite availability without a page reload", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page, "contestant");
  let solved = false;
  let refreshed = false;
  await page.route("**/v1/contestant/me", (r) => {
    if (solved) refreshed = true;
    return r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          { ...assignments[0], release: open },
          {
            ...assignments[1],
            release: solved
              ? open
              : {
                  ...open,
                  available: false,
                  reason: "prerequisites_unsolved",
                  missing_prerequisite_revision_ids: ["rev-1"],
                },
          },
        ],
      },
    });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("提交状态", { exact: true })).toBeVisible();
  solved = true;
  await page.clock.fastForward(16000);
  await expect.poll(() => refreshed).toBe(true);
  await page.getByRole("link", { name: "返回赛题", exact: true }).click();
  await page.getByRole("button", { name: "卡片", exact: true }).click();
  await expect(page.getByText("请先完成此对局的全部前置赛题")).toHaveCount(0);
  await expect(page.getByText("红队席位 · 可切换环境")).toBeVisible();
});

test("closing while the task is mounted removes cached task content on polling", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page, "contestant");
  let isClosed = false;
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], release: isClosed ? closed : open }],
      },
    }),
  );
  await page.route("**/v1/contestant/assignments/a1/scenario", (r) =>
    r.fulfill({
      json: { name: "scoped task", task_low: "sensitive task body" },
    }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByText("sensitive task body")).toBeVisible();
  isClosed = true;
  await page.clock.fastForward(31000);
  await expect(page.getByText("管理员已统一关闭此赛题")).toBeVisible();
  await expect(page.getByText("sensitive task body")).toHaveCount(0);
  await expect(page.getByLabel("Flag", { exact: true })).toHaveCount(0);
});

test("a reset conflict lists the blocking environments without reporting success", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/scenario-release", (r) =>
    r.fulfill({
      status: 409,
      json: { error: "部分环境正在重置，本次发布变更未生效", blockers: ["a1"] },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByLabel("选择发布 边界门户").check();
  await page.getByLabel("批量发布模式").selectOption("force_closed");
  await page.getByLabel("发布操作原因").fill("close phase");
  await page.getByRole("button", { name: "确认应用到 1 道赛题" }).click();
  await expect(
    page
      .getByRole("list", { name: "阻塞发布的重置环境" })
      .getByRole("link", { name: "a1" }),
  ).toHaveAttribute("href", "/admin/campaigns/l1/environments/a1");
});

test("polling never silently rebases a stale full rule edit", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  let version = 1;
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, state: "committed", version } }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "编辑顺序与前置关系" }).click();
  await page.getByLabel("发布操作原因").fill("draft rules");
  version = 2;
  await page.clock.fastForward(31000);
  await expect(
    page.getByText("比赛配置已变化，请取消编辑并重新读取规则后再保存。"),
  ).toBeVisible();
  await expect(
    page.getByRole("button", { name: "保存顺序与规则" }),
  ).toBeDisabled();
  await page.getByRole("button", { name: "取消编辑" }).click();
  await page.getByRole("button", { name: "编辑顺序与前置关系" }).click();
  await expect(
    page.getByRole("button", { name: "保存顺序与规则" }),
  ).toBeEnabled();
});

for (const disclosure of ["mid", "high"]) {
  test(`empty ${disclosure} task displays the low-level fallback`, async ({
    page,
  }) => {
    await mock(page, "contestant");
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({ json: { ...campaign, disclosure } }),
    );
    await page.route("**/v1/contestant/assignments/*/scenario", (route) =>
      route.fulfill({
        json: {
          revision_id: "rev-1",
          name: "边界门户",
          description: "General description",
          task_low: "Low-level fallback task",
          task_mid: "",
          task_high: "",
        },
      }),
    );
    await page.goto("/campaigns/l1/challenges/a1");
    await expect(
      page.getByText("Low-level fallback task", { exact: true }),
    ).toBeVisible();
  });
}
