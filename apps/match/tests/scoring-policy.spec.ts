import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";
for (const fixed of [false, true]) {
  test(`opening campaign freezes ${fixed ? "fixed" : "default dynamic"} policy`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({ json: { ...campaign, state: "committed" } }),
    );
    let body: unknown;
    await page.route("**/v1/campaigns/l1/open", (r) => {
      body = r.request().postDataJSON();
      return r.fulfill({ json: { campaign_id: "l1", state: "open" } });
    });
    await page.route("**/v1/campaigns", (r) =>
      r.fulfill({ json: { campaigns: [{ ...campaign, state: "committed" }] } }),
    );
    await page.goto("/admin/campaigns");
    await page
      .getByRole("button", { name: `${campaign.name}的更多操作` })
      .click();
    await page.getByRole("menuitem", { name: "开赛", exact: true }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog.getByLabel("最低分比例（%）")).toHaveValue("90");
    await expect(dialog.getByLabel("半衰队伍数")).toHaveValue("5");
    if (fixed) await dialog.getByLabel("计分策略").selectOption("fixed");
    await dialog.getByRole("button", { name: "确认开赛" }).click();
    await expect(dialog).toHaveCount(0);
    expect(body).toEqual({
      scoring_policy: fixed
        ? { mode: "fixed", minimum_percent: 0, half_life_teams: 0 }
        : {
            mode: "locked_exponential",
            minimum_percent: 90,
            half_life_teams: 5,
          },
    });
  });
}
