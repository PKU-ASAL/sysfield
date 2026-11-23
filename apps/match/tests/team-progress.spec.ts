import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
test("matrix and table share cursor, page size and export scope", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/team-progress?*", (route) => {
    const after = new URL(route.request().url()).searchParams.get("after");
    return route.fulfill({
      json: {
        snapshot_at: "2026-11-10T12:00:00Z",
        teams: [
          {
            id: after || "first",
            name: "值班队",
            activated: true,
            matches: [],
          },
        ],
        next: after ? undefined : "second",
      },
    });
  });
  await page.goto("/admin/campaigns/l1?view=progress");
  await page.getByRole("button", { name: "下一页队伍" }).click();
  await page.getByRole("tab", { name: "表格", exact: true }).click();
  await expect(page.getByLabel("队伍分页")).toContainText("第 2 页");
  const csv = page.getByRole("link", { name: "导出当前页 CSV" });
  await expect(csv).toHaveAttribute(
    "href",
    /after=second.*limit=10&format=csv/,
  );
  await page.getByLabel("每页记录数").click();
  await page.getByRole("option", { name: "25 队" }).click();
  await expect(page.getByLabel("队伍分页")).toContainText("第 1 页");
  await expect(csv).toHaveAttribute("href", /after=&.*limit=25&format=csv/);
});
test("administrator sees named teams, per-scenario lanes and distinct completion/anomaly states", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/team-progress*", (r) =>
    r.fulfill({
      json: {
        snapshot_at: "2026-11-10T12:00:00Z",
        teams: [
          {
            id: "team-a",
            name: "第一队",
            user_id: "u1",
            activated: true,
            matches: [
              {
                id: "m1",
                role: "red",
                red_team_id: "team-a",
                red_name: "第一队",
                lanes: [
                  {
                    assignment_id: "a1",
                    revision_id: "rev-1",
                    name: "边界门户",
                    ordinal: 0,
                    generation: 1,
                    state: "ready",
                    release: { available: true, mode: "auto" },
                    total: 2,
                    solved: 1,
                    foreign_submissions: 1,
                    goals: [
                      {
                        number: 1,
                        key: "first",
                        points: 100,
                        solved: true,
                        solved_at: "2026-11-10T11:00:00Z",
                        award_generation: 0,
                      },
                      { number: 2, key: "second", points: 100, solved: false },
                    ],
                  },
                ],
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1");
  await page.getByRole("tab", { name: "队伍进度" }).click();
  const matrix = page.getByRole("table", { name: "检查点矩阵" });
  await matrix
    .getByRole("button", { name: /第一队.*检查点 1.*已完成/ })
    .click();
  await expect(page.getByRole("dialog")).toContainText("完成于 G0");
  await page.getByRole("dialog").getByRole("button", { name: "关闭" }).click();
  await expect(matrix).toContainText("未分配");
  await page.getByRole("tab", { name: "表格", exact: true }).click();
  await expect(page.getByRole("table", { name: "队伍赛题进度" })).toContainText(
    "第一队",
  );
  await expect(page.getByRole("table", { name: "队伍赛题进度" })).toContainText(
    "1/2",
  );
  await page.getByRole("button", { name: "展开 第一队" }).click();
  await expect(
    page.getByRole("region", { name: "第一队的赛题泳道" }),
  ).toBeVisible();
  const solved = page.getByRole("button", { name: "检查点 1：已完成" });
  await expect(solved).toHaveAttribute("data-state", "solved");
  await expect(
    page.getByRole("button", { name: "检查点 2：未完成" }),
  ).toHaveAttribute("data-state", "unsolved");
  await solved.click();
  await expect(page.getByRole("dialog")).toContainText("完成于 G0");
  await expect(page.getByRole("dialog")).toContainText("当前环境 G1");
  await page.getByRole("dialog").getByRole("button", { name: "关闭" }).click();
  await expect(page.getByText("异常提交 1 次")).toBeVisible();
});
