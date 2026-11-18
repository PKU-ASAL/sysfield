import { test, expect, type Page } from "@playwright/test";
import { mock, assignments } from "./fixtures";

// The contestant's own environment, in the state under test.
async function workspace(page: Page, state: Record<string, unknown>) {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], ...state }],
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  return page.getByRole("region", { name: "环境状态说明" });
}

test("a preparing environment says it will update by itself", async ({
  page,
}) => {
  const notice = await workspace(page, {
    phase: "converging",
    outcome: null,
    failure_class: null,
  });
  await expect(notice).toContainText("环境尚未就绪，状态会自动更新");
});

test("a failed start that is being rebuilt says the platform is retrying", async ({
  page,
}) => {
  const notice = await workspace(page, {
    phase: "failed",
    outcome: null,
    failure_class: null,
  });
  await expect(notice).toContainText("本次启动失败，平台正在自动重建");
  await expect(notice).not.toContainText("申请重置");
});

test("a finally failed environment gives the reason and asks for a reset instead of promising an update", async ({
  page,
}) => {
  const notice = await workspace(page, {
    phase: "failed",
    outcome: "failed",
    failure_class: "rebuild_exhausted",
    failure_message:
      "topology converge failed and the rebuild budget is exhausted",
  });
  await expect(notice.getByRole("alert")).toContainText("环境多次启动失败");
  await expect(notice).toContainText("申请重置");
  await expect(notice).not.toContainText("自动更新");
  // The internal message is for administrators.
  await expect(page.getByText("rebuild budget")).toHaveCount(0);
});

test("a timed out environment names the timeout", async ({ page }) => {
  const notice = await workspace(page, {
    phase: "converging",
    outcome: "failed",
    failure_class: "timeout",
    failure_message: "assignment did not reach ready before its deadline",
  });
  await expect(notice.getByRole("alert")).toContainText(
    "环境没有在期限内准备完成",
  );
  await expect(notice).not.toContainText("自动更新");
});

test("a ready environment shows no status notice", async ({ page }) => {
  const notice = await workspace(page, {});
  await expect(page.getByText("环境与接入")).toBeVisible();
  await expect(notice).toHaveCount(0);
});
