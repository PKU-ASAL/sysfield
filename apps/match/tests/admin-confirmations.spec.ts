import { expect, test } from "@playwright/test";
import { campaign, mock } from "./fixtures";

test("campaign list archive requires confirmation and keeps errors retryable", async ({
  page,
}) => {
  await mock(page);
  let calls = 0;
  await page.route("**/v1/campaigns/l1/archive", (r) => {
    calls++;
    return calls === 1
      ? r.fulfill({ status: 409, json: { error: "状态已变化，请刷新" } })
      : r.fulfill({ json: { archived: true } });
  });
  await page.goto("/admin/campaigns");
  await page.getByRole("button", { name: "春季攻防演练的更多操作" }).click();
  await page.getByRole("menuitem", { name: "归档", exact: true }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("春季攻防演练");
  await expect(dialog).toContainText("成绩");
  expect(calls).toBe(0);
  await dialog.getByRole("button", { name: "取消" }).click();
  expect(calls).toBe(0);
  await page.getByRole("button", { name: "春季攻防演练的更多操作" }).click();
  await page.getByRole("menuitem", { name: "归档", exact: true }).click();
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).toContainText("状态已变化，请刷新");
  expect(calls).toBe(1);
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  expect(calls).toBe(2);
});

test("team token generation confirms rotation and prevents duplicate submission", async ({
  page,
}) => {
  await mock(page);
  let calls = 0;
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/teams/team-a/invitations", async (r) => {
    calls++;
    await gate;
    await r.fulfill({
      json: {
        invitation: "new-team-token",
        expires_at: "2099-01-01T00:00:00Z",
      },
    });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "生成激活邀请", exact: true }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("第一队");
  await expect(dialog).toContainText("相关会话和 Agent 凭据将立即失效");
  expect(calls).toBe(0);
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog.getByRole("button", { name: "处理中…" })).toBeDisabled();
  await expect(dialog.getByRole("button", { name: "取消" })).toBeDisabled();
  expect(calls).toBe(1);
  release();
  await expect(dialog).not.toBeVisible();
  await expect(page.getByText(/new-team-token/)).toHaveCount(0);
  await page.getByRole("button", { name: "显示邀请链接" }).click();
  await expect(
    page.getByText(/new-team-token/, { exact: false }),
  ).toBeVisible();
  await page.getByRole("button", { name: "重新生成邀请链接" }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "取消" })
    .click();
  expect(calls).toBe(1);
});

test("sessions can be revoked after reload without generating a token", async ({
  page,
}) => {
  await mock(page);
  let calls = 0;
  await page.route("**/teams/team-a/sessions/revoke", (r) => {
    calls++;
    return r.fulfill({ json: { revoked: true } });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.reload();
  await page.getByRole("button", { name: "撤销队伍登录 session" }).click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toContainText("第一队");
  await expect(dialog).toContainText("仍可再次登录");
  expect(calls).toBe(0);
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  expect(calls).toBe(1);
});

for (const state of ["draft", "closed", "archived", "expired"]) {
  test(`team enrollment is disabled for ${state}`, async ({ page }) => {
    await mock(page);
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({
        json: {
          ...campaign,
          state: state === "expired" ? "open" : state,
          window_close_at:
            state === "expired"
              ? "2020-01-01T00:00:00Z"
              : campaign.window_close_at,
        },
      }),
    );
    await page.goto("/admin/campaigns/l1/participants");
    await expect(page.getByRole("button", { name: "添加队伍" })).toBeDisabled();
    await expect(
      page.getByText(
        state === "draft"
          ? "比赛尚未确认，暂不能添加队伍"
          : "比赛报名已结束，不能添加队伍",
        { exact: true },
      ),
    ).toBeVisible();
  });
}

test("committed campaigns can enroll before opening, but an open dialog cannot submit after closing time", async ({
  page,
}) => {
  await mock(page);
  await page.clock.install({ time: new Date("2026-10-17T10:00:00Z") });
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        state: "committed",
        window_open_at: "2026-10-17T10:00:30Z",
        window_close_at: "2026-10-17T10:01:00Z",
      },
    }),
  );
  let creates = 0;
  await page.route("**/v1/campaigns/l1/teams", (r) => {
    creates++;
    return r.fulfill({ json: {} });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await expect(page.getByRole("button", { name: "添加队伍" })).toBeEnabled();
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "新建队伍" }).click();
  await page.clock.fastForward(61_000);
  await expect(
    page.getByRole("dialog").getByRole("button", { name: "创建队伍" }),
  ).toBeDisabled();
  expect(creates).toBe(0);
});

test("token failure stays in confirmation and retry shows only the successful new token", async ({
  page,
}) => {
  await mock(page);
  let calls = 0;
  await page.route("**/teams/team-a/invitations", (r) => {
    calls++;
    return calls === 1
      ? r.fulfill({ status: 500, json: { error: "暂时无法生成" } })
      : r.fulfill({
          json: {
            invitation: "retry-token",
            expires_at: "2099-01-01T00:00:00Z",
          },
        });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "生成激活邀请", exact: true }).click();
  const dialog = page.getByRole("alertdialog");
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).toContainText("暂时无法生成");
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog).not.toBeVisible();
  await expect(page.getByText(/retry-token/)).toHaveCount(0);
  await page.getByRole("button", { name: "显示邀请链接" }).click();
  await expect(page.getByText(/retry-token/)).toBeVisible();
  expect(calls).toBe(2);
});

test("roster import preview cannot be submitted after the window closes", async ({
  page,
}) => {
  await mock(page);
  await page.clock.install({ time: new Date("2026-10-17T10:00:00Z") });
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: { ...campaign, window_close_at: "2026-10-17T10:01:00Z" },
    }),
  );
  let imports = 0;
  await page.route("**/v1/campaigns/l1/teams/import", (r) => {
    imports++;
    return r.fulfill({ json: {} });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByLabel("队伍名单").fill("2000010001,张三");
  await dialog.getByRole("button", { name: "预览导入" }).click();
  await expect(dialog.getByRole("button", { name: "完成导入" })).toBeEnabled();
  await page.clock.fastForward(61_000);
  await expect(dialog.getByRole("button", { name: "完成导入" })).toBeDisabled();
  await expect(dialog).toContainText("比赛报名已结束，不能添加队伍");
  expect(imports).toBe(0);
});
