import { expect, test } from "@playwright/test";
import { campaign, mock } from "./fixtures";

test("campaign imports existing global revisions and removes only its reference", async ({
  page,
}) => {
  await mock(page);
  let scenarios = [campaign.scenarios[0]];
  const requests: unknown[] = [];
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: { ...campaign, state: "committed", teams: [], scenarios },
    }),
  );
  await page.route("**/v1/scenarios", (route) =>
    route.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户" },
          { revision_id: "rev-2", name: "订单服务" },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/scenarios", async (route) => {
    expect(route.request().method()).toBe("PUT");
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    const body = route.request().postDataJSON();
    requests.push(body);
    scenarios = body.scenarios;
    await route.fulfill({ json: { updated: true } });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await expect(page.getByRole("button", { name: "移除赛题" })).toBeDisabled();
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "从全局赛题导入" });
  await expect(dialog.getByRole("checkbox")).toHaveCount(1);
  await dialog.getByRole("checkbox").check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toBeVisible();
  expect(requests[0]).toEqual({
    expected_revision_ids: ["rev-1"],
    scenarios: campaign.scenarios,
  });
  await page
    .getByRole("row")
    .filter({ hasText: "订单服务" })
    .getByRole("button", { name: "移除赛题" })
    .click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认" })
    .click();
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toHaveCount(0);
  expect(requests[1]).toEqual({
    expected_revision_ids: ["rev-1", "rev-2"],
    scenarios: [campaign.scenarios[0]],
  });
});

for (const [state, teams] of [
  ["open", []],
  ["archived", []],
  ["committed", campaign.teams],
] as const) {
  test(`scenario changes are unavailable for ${state} with ${teams.length} teams`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({ json: { ...campaign, state, teams } }),
    );
    await page.goto("/admin/campaigns/l1/challenges");
    await expect(page.getByRole("button", { name: "导入赛题" })).toBeDisabled();
    await expect(page.getByRole("button", { name: "移除赛题" })).toHaveCount(0);
  });
}

test("new campaign selects global revisions without global management actions", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/new");
  await expect(page.getByLabel("名称", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "导入赛题" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "移除赛题" })).toHaveCount(0);
});

test("campaign import conflict keeps the selection and reports the failure", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({
      json: {
        ...campaign,
        state: "committed",
        teams: [],
        scenarios: [campaign.scenarios[0]],
      },
    }),
  );
  await page.route("**/v1/scenarios", (route) =>
    route.fulfill({
      json: { scenarios: [{ revision_id: "rev-2", name: "订单服务" }] },
    }),
  );
  await page.route("**/v1/campaigns/l1/scenarios", (route) =>
    route.fulfill({
      status: 409,
      json: { error: "赛题配置已冻结，请刷新比赛" },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "从全局赛题导入" });
  await dialog.getByRole("checkbox").check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect(dialog.getByText("赛题配置已冻结，请刷新比赛")).toBeVisible();
  await expect(dialog.getByRole("checkbox")).toBeChecked();
});
