import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

for (const mode of ["offensive", "adversarial"]) {
  test(`${mode} uses the same team names and roles in matches and logs`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({
        json: {
          ...campaign,
          mode,
          teams: [...campaign.teams, { id: "team-b", name: "第二队" }],
        },
      }),
    );
    await page.route("**/v1/campaigns/l1/matches", (route) =>
      route.fulfill({
        json: {
          matches: [
            {
              id: "group-a",
              campaign_id: "l1",
              red_team_id: "team-a",
              blue_team_id: "team-b",
              max_active_environments: 1,
              environments: [],
            },
            {
              id: "group-b",
              campaign_id: "l1",
              red_team_id: "team-b",
              blue_team_id: "team-a",
              max_active_environments: 1,
              environments: [],
            },
          ],
        },
      }),
    );
    const blueRole = mode === "offensive" ? "蓝队观测" : "蓝队";
    const firstLabel = `红队：第一队 · ${blueRole}：第二队`;
    const secondLabel = `红队：第二队 · ${blueRole}：第一队`;
    await page.goto("/match/admin/campaigns/l1/matches");
    await expect(
      page.getByRole("button", { name: new RegExp(firstLabel) }),
    ).toBeVisible();
    await page.goto("/match/admin/campaigns/l1/logs");
    const select = page.getByRole("combobox", { name: "对局", exact: true });
    await expect(select).toContainText(firstLabel);
    await select.click();
    await page.getByRole("option", { name: new RegExp(secondLabel) }).click();
    await expect(select).toContainText(secondLabel);
    await expect(select).not.toContainText("group-b");
    const link = page.getByRole("link", { name: "打开 Grafana Explore" });
    await expect(link).toHaveAttribute("href", /match_id=group-b/);
  });
}

test("administrator can open Match logs across the campaign time window", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          { id: "history-match", red_team_id: "team-a", environments: [] },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/logs");
  await page.getByRole("checkbox", { name: /查询整个比赛时间窗/ }).check();
  const href = await page
    .getByRole("link", { name: "打开 Grafana Explore" })
    .getAttribute("href");
  const url = new URL(href!, "http://example.test");
  expect(url.searchParams.get("match_id")).toBe("history-match");
  const left = JSON.parse(url.searchParams.get("left")!);
  expect(left.range.from).toBe(String(Date.parse("2020-01-01T00:00:00Z")));
  expect(Number(left.range.to)).toBeLessThanOrEqual(Date.now());
});
