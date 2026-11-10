import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";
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
