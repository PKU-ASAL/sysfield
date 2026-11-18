import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

const detail = {
  assignment_id: "a1",
  campaign_id: "l1",
  team_id: "team-a",
  scenario_revision_id: "rev-1",
  ready_deadline_at: "2099-01-01T00:00:00Z",
  phase: "converging",
  outcome: null,
  failure_class: null,
  failure_message: null,
  topology: { name: "cf-l1-team-a-rev1-g1", nodes: [] },
  conditions: [],
  events: [],
};

test("environment detail shows every generation's runtime state and flags the one that needs attention", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/assignments/a1", (r) => r.fulfill({ json: detail }));
  await page.route("**/v1/assignments/a1/runtime", (r) =>
    r.fulfill({
      json: {
        assignment_id: "a1",
        generation: 1,
        generations: [
          {
            generation: 1,
            topology: "cf-l1-team-a-rev1-g1",
            worker: "worker-b",
            placed_at: "2026-11-18T01:00:00Z",
            diagnosis: "in_progress",
            operation: {
              intent: "apply",
              status: "running",
              run_id: "op-new",
              attempts: 1,
              retries: 0,
            },
          },
          {
            generation: 0,
            topology: "cf-l1-team-a-rev1-g0",
            worker: "worker-a",
            placed_at: "2026-11-18T00:00:00Z",
            diagnosis: "needs_recovery",
            operation: {
              intent: "rebuild",
              status: "failed",
              run_id: "op-old",
              error_code: "action_uncertain",
              attempts: 3,
              retries: 5,
            },
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/environments/a1");
  const runtime = page.getByRole("region", { name: "运行位置", exact: true });
  await expect(runtime).toBeVisible();
  const rows = runtime.getByRole("row");
  // Header plus one row per generation, newest first.
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(1)).toContainText("第 1 代");
  await expect(rows.nth(1)).toContainText("worker-b");
  await expect(rows.nth(1)).toContainText("进行中");
  await expect(rows.nth(2)).toContainText("第 0 代");
  await expect(rows.nth(2)).toContainText("cf-l1-team-a-rev1-g0");
  await expect(rows.nth(2)).toContainText("需要处理");
  await expect(rows.nth(2)).toContainText("op-old");
  await expect(rows.nth(2)).toContainText("action_uncertain");
  await expect(rows.nth(2)).toContainText("已重试 5 次");
  await expect(
    page.getByRole("alert").filter({ hasText: "第 0 代需要处理" }),
  ).toContainText("worker-a");
});

test("environment detail says when the runtime journal is unavailable", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/assignments/a1", (r) => r.fulfill({ json: detail }));
  await page.route("**/v1/assignments/a1/runtime", (r) =>
    r.fulfill({ status: 503, json: { error: "runtime journal unavailable" } }),
  );
  await page.goto("/admin/campaigns/l1/environments/a1");
  const runtime = page.getByRole("region", { name: "运行位置", exact: true });
  await expect(runtime.getByRole("alert")).toContainText("运行日志暂不可用");
});
