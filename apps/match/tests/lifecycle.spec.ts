import { test, expect } from "@playwright/test";
import { mock, campaign, assignments } from "./fixtures";

test("partial import retains input and exposes row failures", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page.getByLabel("队伍名单").fill("2000010001,张三\n2000010002,李四");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByText("第 2 行：学号格式错误", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "返回修改" }).click();
  await expect(page.getByLabel("队伍名单")).toHaveValue(/2000010001/);
  await page.getByRole("button", { name: "取消导入" }).click();
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await expect(page.getByLabel("队伍名单")).toBeEmpty();
});

test("roster preview uses the server CSV parser", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/teams/import/preview", async (route) => {
    expect(route.request().postDataJSON()).toEqual({
      csv: 'student_id,name\n1001,"Ada, Lovelace"',
    });
    await route.fulfill({
      json: { rows: [{ id: "1001", name: "Ada, Lovelace" }] },
    });
  });
  await page.goto("/match/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page
    .getByLabel("队伍名单")
    .fill('student_id,name\n1001,"Ada, Lovelace"');
  await page.getByRole("button", { name: "预览导入" }).click();
  await expect(page.getByRole("cell", { name: "Ada, Lovelace" })).toBeVisible();
  await expect(page.getByRole("cell", { name: "student_id" })).toHaveCount(0);
});

test("competition code stays visible after reload and resets explicitly", async ({
  page,
}) => {
  await mock(page);
  let code = "panda-river-quick-fox";
  await page.route("**/v1/campaigns/l1/access-code", (route) =>
    route.fulfill({ json: { access_code: code, configured: true } }),
  );
  await page.route("**/v1/campaigns/l1/access-code/reset", (route) => {
    code = "alpha-basil-crane-delta";
    return route.fulfill({ json: { access_code: code, configured: true } });
  });
  await page.goto("/match/admin/campaigns/l1/participants");
  await expect(
    page.getByRole("textbox", { name: "比赛码", exact: true }),
  ).toHaveValue(code);
  await page.reload();
  await expect(
    page.getByRole("textbox", { name: "比赛码", exact: true }),
  ).toHaveValue(code);
  await page.getByRole("button", { name: "重置比赛码", exact: true }).click();
  await page.getByRole("button", { name: "确认", exact: true }).click();
  await expect(
    page.getByRole("textbox", { name: "比赛码", exact: true }),
  ).toHaveValue("alpha-basil-crane-delta");
});

test("committed campaign environments are shown as waiting for kickoff", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, state: "committed" } }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  await expect(page.getByText("待开赛", { exact: true })).toHaveCount(
    assignments.length * 2,
  );
  await expect(page.getByText("开赛后采样", { exact: true })).toHaveCount(
    assignments.length,
  );
});

test("open campaign shows four environment preparation metric cards", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.locator('[data-slot="card"]')).toHaveCount(4);
  for (const [label, value] of [
    ["已就绪", "1 / 2"],
    ["准备中", "0"],
    ["失败", "0"],
    ["准备超时", "0"],
  ]) {
    await expect(summary.getByText(label, { exact: true })).toBeVisible();
    await expect(
      summary.getByText(value, { exact: true }).first(),
    ).toBeVisible();
  }
  await expect(summary.getByText("没有待完成环境")).toHaveCount(0);
});

test("environment preparation summary includes non-timeout failures", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/assignments", (route) =>
    route.fulfill({
      json: {
        assignments: [
          {
            ...assignments[0],
            phase: "failed",
            outcome: "failed",
            failure_class: "assertion_failed",
          },
        ],
        ready_count: 0,
        failed_count: 1,
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments");
  const summary = page.getByRole("region", { name: "环境准备" });
  await expect(summary.getByText("失败", { exact: true })).toBeVisible();
  await expect(summary.getByText("1", { exact: true })).toBeVisible();
});

test("unavailable enrollment rejects the import with one message", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/teams/import", (route) =>
    route.fulfill({
      status: 409,
      json: { error: "比赛当前不接受报名" },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page.getByLabel("队伍名单").fill("2000010001,张三\n2000010002,李四");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByText("比赛当前不接受报名", { exact: true }),
  ).toHaveCount(1);
  await expect(page.getByText(/已导入 \d/)).toHaveCount(0);
  await page.getByRole("button", { name: "返回修改" }).click();
  await expect(page.getByLabel("队伍名单")).toHaveValue(
    "2000010001,张三\n2000010002,李四",
  );
});
