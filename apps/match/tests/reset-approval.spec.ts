import { test, expect, type Page } from "@playwright/test";
import { mock } from "./fixtures";
async function mockDetail(page: Page) {
  await page.route("**/v1/assignments/a1", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        campaign_id: "l1",
        team_id: "team-a",
        scenario_revision_id: "rev-1",
        ready_deadline_at: "2099-01-01T00:00:00Z",
        phase: "ready",
        outcome: "ready",
        topology: { name: "cf-test-g0", nodes: [] },
        conditions: [],
        events: [],
        failure_class: null,
        failure_message: null,
      },
    }),
  );
}
test("administrator can discover, approve and follow a durable reset", async ({
  page,
}) => {
  await mock(page);
  await mockDetail(page);
  let status = "awaiting_approval";
  await page.route("**/v1/assignments/a1/reset-requests", (route) =>
    route.fulfill({
      json: {
        requests: [
          { id: "reset-1", status, reason: "题目服务崩溃", old_generation: 0 },
        ],
      },
    }),
  );
  await page.route("**/v1/reset-requests/reset-1/approve", (route) => {
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    status = "running";
    return route.fulfill({ json: { id: "reset-1", status } });
  });
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("题目服务崩溃", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "批准重置" }).click();
  await expect(page.getByText("撤销与清理中", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "批准重置" })).toHaveCount(0);
  await expect(page.getByText("已完成", { exact: true })).toHaveCount(0);
});
test("failed reset history read is not an empty history", async ({ page }) => {
  await mock(page);
  await mockDetail(page);
  await page.route("**/v1/assignments/a1/reset-requests", (route) =>
    route.fulfill({
      status: 503,
      json: { error: "服务暂不可用" },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("服务暂不可用", { exact: true })).toBeVisible();
  await expect(page.getByText("暂无重置请求")).toHaveCount(0);
});

test("empty reset history is explicit and reasons accept multiple lines", async ({
  page,
}) => {
  await mock(page);
  await mockDetail(page);
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("暂无重置请求", { exact: true })).toBeVisible();
  const reason = page.getByLabel("重置原因", { exact: true });
  await expect(reason).toHaveJSProperty("tagName", "TEXTAREA");
  await reason.fill("服务不可用\n已尝试重新连接");
  await expect(reason).toHaveValue("服务不可用\n已尝试重新连接");
});

test("long reset reasons preserve full multiline evidence behind expansion", async ({
  page,
}) => {
  await mock(page);
  await mockDetail(page);
  const reason = "服务诊断记录\n" + "重复连接失败".repeat(50);
  await page.route("**/v1/assignments/a1/reset-requests", (r) =>
    r.fulfill({
      json: {
        requests: [{ id: "long", status: "failed", reason, old_generation: 0 }],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  const details = page
    .locator("details")
    .filter({ hasText: "查看完整重置原因" });
  await expect(details.locator("p")).not.toBeVisible();
  await details.locator("summary").click();
  await expect(details.locator("p")).toHaveText(reason);
});
