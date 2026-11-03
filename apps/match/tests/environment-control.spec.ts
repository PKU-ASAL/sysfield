import { test, expect } from "@playwright/test";
import { mock, assignments } from "./fixtures";

test("admin pauses only the selected assignment and sees the lock", async ({
  page,
}) => {
  await mock(page);
  let paused = false;
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: assignments.map((a, i) => ({
          ...a,
          control_version: 1,
          ...(i === 0
            ? { admin_paused: paused, active: !paused, suspend_pending: paused }
            : {}),
        })),
        ready_count: paused ? 0 : 1,
        failed_count: 0,
      },
    }),
  );
  await page.route("**/v1/assignments/a1/pause", async (r) => {
    expect(r.request().postDataJSON()).toEqual({
      reason: "free memory",
      expected_generation: 0,
      expected_version: 1,
    });
    expect(r.request().headers()["idempotency-key"]).toBeTruthy();
    paused = true;
    await r.fulfill({
      status: 202,
      json: { accepted: true, operation: "pause", assignment_id: "a1" },
    });
  });
  await page.goto("/match/admin/campaigns/l1/environments");
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await page.getByRole("menuitem", { name: "暂停环境", exact: true }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByRole("button", { name: "确认操作" })).toBeDisabled();
  await page.getByRole("textbox", { name: "操作原因" }).fill("free memory");
  await page.getByRole("button", { name: "确认操作" }).click();
  await expect(page.getByText("暂停回收中", { exact: true })).toBeVisible();
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "恢复环境", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByRole("menuitem", { name: "重置环境", exact: true }),
  ).toHaveCount(0);
});

test("archive remains visible, distinguishes admission from cleanup, and never resets", async ({
  page,
}) => {
  await mock(page);
  let archived = false;
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: assignments.map((a, i) => ({
          ...a,
          control_version: 2,
          ...(i === 0
            ? {
                admin_archived: archived,
                retired: archived,
                cleanup_state: archived ? "pending" : "",
                active: !archived,
              }
            : {}),
        })),
        ready_count: 0,
        failed_count: 0,
      },
    }),
  );
  await page.route("**/v1/assignments/a1/archive", async (r) => {
    archived = true;
    await r.fulfill({ status: 202, json: { accepted: true } });
  });
  await page.goto("/match/admin/campaigns/l1/environments");
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await page.getByRole("menuitem", { name: "归档并回收环境" }).click();
  await expect(page.getByRole("dialog")).toContainText("保留成绩、事件和观测");
  await page
    .getByRole("textbox", { name: "操作原因" })
    .fill("finished testing");
  await page.getByRole("button", { name: "确认操作" }).click();
  await expect(page.getByText("归档回收中", { exact: true })).toBeVisible();
  await expect(
    page.getByText("已归档 · 资源已回收", { exact: true }),
  ).toHaveCount(0);
});

test("paused contestant cannot see activation action", async ({ page }) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          {
            ...assignments[0],
            admin_paused: true,
            active: false,
            seat_role: "red",
          },
        ],
      },
    }),
  );
  await page.goto("/match/campaigns/l1/challenges/a1");
  await expect(
    page.getByText("环境已被管理员暂停，必须由管理员恢复。"),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "切换到此题" })).toHaveCount(0);
});

test("admin can resume a completed pause; stale confirmation stays an error", async ({
  page,
}) => {
  await mock(page);
  let stale = true;
  let paused = true;
  await page.route("**/v1/campaigns/l1/assignments", (r) =>
    r.fulfill({
      json: {
        assignments: assignments.map((a, i) => ({
          ...a,
          control_version: 3,
          ...(i === 0
            ? { admin_paused: paused, active: !paused, suspend_pending: false }
            : {}),
        })),
        ready_count: 0,
        failed_count: 0,
      },
    }),
  );
  await page.route("**/v1/assignments/a1/resume", async (r) => {
    expect(r.request().postDataJSON().expected_version).toBe(3);
    if (stale) {
      await r.fulfill({
        status: 409,
        json: { error: "环境状态已更新，请刷新后重新确认" },
      });
    } else {
      paused = false;
      await r.fulfill({ status: 202, json: { accepted: true } });
    }
  });
  await page.goto("/match/admin/campaigns/l1/environments");
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await page.getByRole("menuitem", { name: "恢复环境", exact: true }).click();
  await page
    .getByRole("textbox", { name: "操作原因" })
    .fill("resume by administrator");
  await page.getByRole("button", { name: "确认操作" }).click();
  await expect(page.getByRole("dialog")).toContainText(
    "环境状态已更新，请刷新后重新确认",
  );
  await expect(page.getByText("管理员已暂停", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "取消", exact: true }).click();
  stale = false;
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await page.getByRole("menuitem", { name: "恢复环境", exact: true }).click();
  await page
    .getByRole("textbox", { name: "操作原因" })
    .fill("fresh confirmation");
  await page.getByRole("button", { name: "确认操作" }).click();
  await expect(
    page.getByRole("dialog", { name: "恢复环境？", exact: true }),
  ).toHaveCount(0);
  await expect(page.getByText("管理员已暂停", { exact: true })).toHaveCount(0);
});

for (const operation of [
  { path: "pause", label: "暂停环境" },
  { path: "archive", label: "归档并回收环境" },
]) {
  test(`${operation.path} confirmation retains its target and reason across polling and reordering`, async ({
    page,
  }) => {
    await page.clock.install();
    await mock(page);
    let reordered = false;
    let reads = 0;
    let submitted = false;
    await page.route("**/v1/campaigns/l1/assignments", (route) => {
      reads++;
      const rows = assignments.map((a) => ({ ...a, control_version: 1 }));
      return route.fulfill({
        json: {
          assignments: reordered ? rows.reverse() : rows,
          ready_count: 1,
          failed_count: 0,
        },
      });
    });
    await page.route(`**/v1/assignments/*/${operation.path}`, async (route) => {
      expect(new URL(route.request().url()).pathname).toBe(
        `/v1/assignments/a1/${operation.path}`,
      );
      expect(route.request().postDataJSON()).toEqual({
        reason: "retain this confirmation",
        expected_generation: 0,
        expected_version: 1,
      });
      submitted = true;
      await route.fulfill({ status: 202, json: { accepted: true } });
    });
    await page.goto("/match/admin/campaigns/l1/environments");
    await page
      .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
      .click();
    await page
      .getByRole("menuitem", { name: operation.label, exact: true })
      .click();
    const dialog = page.getByRole("dialog", {
      name: `${operation.label}？`,
      exact: true,
    });
    await expect(dialog).toContainText("a1");
    await page
      .getByRole("textbox", { name: "操作原因" })
      .fill("retain this confirmation");
    const before = reads;
    reordered = true;
    await page.clock.fastForward(16000);
    await expect.poll(() => reads).toBeGreaterThan(before);
    await page.clock.fastForward(16000);
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText("a1");
    await expect(page.getByRole("textbox", { name: "操作原因" })).toHaveValue(
      "retain this confirmation",
    );
    await page.getByRole("button", { name: "确认操作" }).click();
    await expect.poll(() => submitted).toBe(true);
    await expect(dialog).toHaveCount(0);
  });
}
