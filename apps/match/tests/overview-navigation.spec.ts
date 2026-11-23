import { expect, test } from "@playwright/test";
import { campaign, mock } from "./fixtures";

test("rank search, trend selection and progress survive navigation", async ({
  page,
}) => {
  await mock(page);
  const teams = ["alpha", "bravo", "charlie"].map((id, index) => ({
    team_id: id,
    team_name: "同名队",
    campaign_id: "l1",
    pos: index + 1,
    score: 20 - index * 10,
    members: [],
  }));
  await page.route("**/v1/scoreboard/snapshot?*", (route) =>
    route.fulfill({
      json: {
        standings: teams,
        series: teams.slice(0, 2).map((team) => ({
          ...team,
          points: [
            { t: 1762041600, score: 5 },
            { t: 1762128000, score: team.score },
          ],
        })),
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/team-progress*", (route) =>
    route.fulfill({
      json: {
        teams: [{ id: "bravo", name: "同名队", matches: [] }],
        snapshot_at: "2026-01-01T00:00:00Z",
      },
    }),
  );
  await page.goto("/admin/campaigns/l1");
  const search = page.getByRole("searchbox", { name: "筛选排名队伍" });
  await search.fill("bravo");
  const row = page
    .getByRole("tabpanel", { name: "成绩排名" })
    .getByRole("row")
    .filter({ hasText: "bravo" });
  await expect(row.getByRole("cell").first()).toHaveText("2");
  await row.getByRole("button").click();
  await expect(
    page.locator('.recharts-line-curve[stroke-width="4"]'),
  ).toHaveCount(1);
  await expect(page.getByLabel("得分随时间趋势")).toContainText("11月");
  await page.getByRole("link", { name: "查看该队进度" }).click();
  await page.reload();
  await expect(page.getByLabel("搜索队名或队伍 ID")).toHaveValue("bravo");
  await expect(
    page.getByRole("button", { name: "展开 同名队" }),
  ).toHaveAttribute("aria-expanded", "true");
  await page.goBack();
  await expect(row.getByRole("button")).toHaveAttribute("aria-pressed", "true");
  await search.fill("charlie");
  await page
    .getByRole("row")
    .filter({ hasText: "charlie" })
    .getByRole("button")
    .click();
  await expect(page.getByText("该队暂无得分记录")).toBeVisible();
  await expect(
    page.getByRole("link", { name: "查看该队进度" }),
  ).toHaveAttribute("href", /team=charlie/);
  await page.getByRole("tab", { name: "B 榜" }).click();
  await page.reload();
  await expect(page.getByRole("tab", { name: "B 榜" })).toHaveAttribute(
    "aria-selected",
    "true",
  );
});

for (const dynamic of [true, false]) {
  test(`overview explains ${dynamic ? "locked" : "fixed"} scoring on demand`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({
        json: {
          ...campaign,
          scoring_policy: dynamic
            ? {
                mode: "locked_exponential",
                minimum_percent: 80,
                half_life_teams: 3,
              }
            : { mode: "fixed" },
        },
      }),
    );
    await page.goto("/admin/campaigns/l1");
    const example = page.getByText(
      dynamic ? /已有 3 队解出.*90 分/ : /每支队伍.*100 分/,
    );
    await expect(example).toBeHidden();
    await page.getByText(/计分规则/).click();
    await expect(example).toBeVisible();
  });
}
