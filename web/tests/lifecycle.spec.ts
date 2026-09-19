import { test, expect } from "@playwright/test";
import { mock, campaign, assignments } from "./fixtures";

test("partial import retains input and exposes row failures", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/l1/participants/import");
  await page.getByLabel("参加者名单").fill("2000010001,张三\n2000010002,李四");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByText("第 2 行：学号格式错误", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "返回修改" }).click();
  await expect(page.getByLabel("参加者名单")).toHaveValue(/2000010001/);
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
  await page.goto("/admin/campaigns/l1/participants");
  await expect(page.getByRole("textbox", { name: "比赛码", exact: true })).toHaveValue(code);
  await page.reload();
  await expect(page.getByRole("textbox", { name: "比赛码", exact: true })).toHaveValue(code);
  await page.getByRole("button", { name: "重置比赛码", exact: true }).click();
  await page.getByRole("button", { name: "确认", exact: true }).click();
  await expect(page.getByRole("textbox", { name: "比赛码", exact: true })).toHaveValue(
    "alpha-basil-crane-delta",
  );
});

test("committed campaign environments are shown as waiting for kickoff", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, state: "committed" } }),
  );
  await page.goto("/admin/campaigns/l1/environments");
  await expect(page.getByText("待开赛", { exact: true })).toHaveCount(assignments.length * 2);
  await expect(page.getByText("开赛后采样", { exact: true })).toHaveCount(assignments.length);
});
