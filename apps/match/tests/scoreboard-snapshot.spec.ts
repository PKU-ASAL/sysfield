import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

for (const role of ["admin", "contestant"] as const) {
  test(`${role} uses one snapshot and retains it after a failed refresh`, async ({
    page,
  }) => {
    await mock(page, role);
    const legacy: string[] = [];
    page.on("request", (request) => {
      const path = new URL(request.url()).pathname;
      if (path.startsWith("/v1/") && /\/scoreboard(?:\/history)?$/.test(path))
        legacy.push(path);
    });
    let calls = 0;
    await page.route("**/scoreboard/snapshot*", (route) => {
      const url = new URL(route.request().url());
      expect(url.pathname).toBe(
        role === "admin"
          ? "/v1/scoreboard/snapshot"
          : "/v1/contestant/scoreboard/snapshot",
      );
      expect(url.searchParams.get("campaign_id")).toBe(
        role === "admin" ? "l1" : null,
      );
      if (++calls > 1)
        return route.fulfill({ status: 503, json: { error: "unavailable" } });
      return route.fulfill({
        json: {
          campaign_id: "l1",
          snapshot_at: "2026-11-15T00:00:00Z",
          standings: [
            {
              campaign_id: "l1",
              team_id: "a",
              team_name: "快照队伍",
              name: "快照队伍",
              score: 95,
              pos: 1,
              members: [],
            },
          ],
          series: [
            {
              campaign_id: "l1",
              team_id: "a",
              team_name: "快照队伍",
              name: "快照队伍",
              points: [
                { t: 1700000000, score: 50 },
                { t: 1700000010, score: 95 },
              ],
            },
          ],
        },
      });
    });
    await page.goto(
      role === "admin"
        ? "/admin/campaigns/l1/scoreboard"
        : "/campaigns/l1/scoreboard",
    );
    await expect(
      page.getByRole("cell", { name: "快照队伍", exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole("cell", { name: "95", exact: true }),
    ).toBeVisible();
    await expect(page.locator('[data-slot="chart"]')).toBeVisible();
    await page.getByRole("button", { name: "刷新", exact: true }).click();
    await expect(page.getByRole("alert").first()).toBeVisible();
    await expect(
      page.getByRole("cell", { name: "95", exact: true }),
    ).toBeVisible();
    await expect(page.locator('[data-slot="chart"]')).toBeVisible();
    expect(legacy).toEqual([]);
    expect(calls).toBe(2);
  });
}
