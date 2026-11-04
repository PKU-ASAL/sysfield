import { expect, test } from "@playwright/test";
import { ApiError } from "../src/lib/api";
import { errorMessage } from "../src/lib/errors";
import { assignments, mock } from "./fixtures";

test("scenario switching displays the server rejection without translation", async ({
  page,
}) => {
  const message = "来自服务端的具体切换失败原因";
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          {
            ...assignments[1],
            seat_role: "red",
            phase: "queued",
            outcome: null,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/contestant/assignments/a2/activate", (route) =>
    route.fulfill({ status: 409, json: { error: message } }),
  );
  await page.goto("/campaigns/l1/challenges/a2");
  await page.getByRole("button", { name: "切换到此题", exact: true }).click();
  const dialog = page.getByRole("alertdialog");
  await dialog.getByRole("button", { name: "确认", exact: true }).click();
  await expect(dialog.getByText(message, { exact: true })).toBeVisible();
  await expect(dialog.getByText("操作失败", { exact: true })).toHaveCount(0);
  await expect(
    dialog.getByRole("button", { name: "确认", exact: true }),
  ).toBeEnabled();
});

const resetCases = [
  ["reset_suspending", "环境正在停止，暂时无法重置"],
  ["reset_removed", "赛题已移除，无法重置环境"],
  ["reset_disabled", "比赛未开放选手重置申请"],
  ["reset_quota_exhausted", "本环境的重置次数已用完"],
  ["reset_cooldown", "重置冷却时间尚未结束"],
  ["reset_not_started", "比赛尚未开始，无法重置环境"],
  ["reset_closed", "比赛已结束，无法重置环境"],
  ["reset_inactive", "环境处于休眠状态，请先激活环境"],
  ["reset_awaiting_approval", "已有重置申请等待审批"],
  ["reset_pending", "已有重置申请等待执行"],
  ["reset_running", "环境已在重置"],
  ["reset_payload_changed", "重置申请内容与上次提交不一致"],
  ["reset_decided", "重置申请已处理，不能再次审批"],
  ["reset_reason_required", "请填写重置原因"],
  ["reset_reason_too_long", "重置原因过长"],
];
for (const [code, message] of resetCases) {
  test(`reset rejection identifies ${code}`, async ({ page }) => {
    await mock(page, "contestant");
    await page.route("**/v1/assignments/a1/reset", (route) =>
      route.fulfill({
        status: code.startsWith("reset_reason") ? 400 : 409,
        json: { error: message, code },
      }),
    );
    await page.goto("/campaigns/l1/challenges/a1");
    await page.getByLabel("重置原因", { exact: true }).fill("服务异常");
    await page
      .getByRole("button", { name: "提交重置申请", exact: true })
      .click();
    await expect(page.getByText(message, { exact: true })).toBeVisible();
    await expect(
      page.getByText("当前不允许重置环境", { exact: true }),
    ).toHaveCount(0);
    await expect(page.getByText(/reset: policy/)).toHaveCount(0);
  });
}

test("unknown reason codes never become user text", () => {
  expect(errorMessage(new ApiError(409, "操作失败", { code: "private" }))).toBe(
    "操作失败",
  );
});

test("the API message is displayed without code or text translation", () => {
  const message = "来自服务端的新业务提示";
  expect(errorMessage(new ApiError(409, message, { code: "unknown" }))).toBe(
    message,
  );
  expect(errorMessage(new ApiError(400, message))).toBe(message);
});
