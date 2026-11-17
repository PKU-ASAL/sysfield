import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("B leaderboard shows projected score and pending applied version separately", async ({
  page,
}) => {
  await mock(page, "admin");
  await page.route("**/b-score/snapshot*", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        enabled: true,
        snapshot_at: "2026-11-16T00:00:00Z",
        standings: [
          {
            team_id: "red",
            team_name: "红队 Alpha",
            base_score: 100,
            score: 90,
            pos: 1,
          },
        ],
        targets: [
          {
            assignment_id: "a",
            scenario_revision_id: "sha256:r",
            generation: 1,
            team_id: "red",
            team_name: "红队 Alpha",
            match_id: "match-1",
            display_name: "L3 环境",
            deduction_basis_points: 2000,
            applied_basis_points: 1000,
            accepted_version: 2,
            applied_version: 1,
            status: "pending",
            awards: [
              {
                award_id: 1,
                objective_key: "flag-1",
                base_score: 100,
                net_score: 90,
              },
            ],
            objective_adjustments: [
              {
                objective_key: "flag-1",
                deduction_basis_points: 2000,
                applied_basis_points: 1000,
                accepted_version: 2,
                applied_version: 1,
                use_environment_default: false,
                status: "pending",
              },
            ],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1");
  await expect(
    page.getByRole("heading", { name: "B 榜 · 扣减后成绩" }),
  ).toBeVisible();
  await expect(
    page.getByText("已应用 10% · 已接收 20%", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("等待更新", { exact: true })).toBeVisible();
  await expect(
    page.getByText(
      /计分点独立扣减：flag-1 · 已应用 10% \/ 已接收 20%（等待更新）/,
    ),
  ).toBeVisible();
  await expect(
    page.getByRole("cell", { name: "90", exact: true }).first(),
  ).toBeVisible();
});
