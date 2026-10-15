import { expect, test, type Page } from "@playwright/test";
import { campaign, mock } from "./fixtures";

const matches = [
  {
    id: "m1",
    campaign_id: "l1",
    red_team_id: "team-a",
    max_active_environments: 1,
    environments: [
      {
        assignment_id: "a1",
        scenario_revision_id: "rev-1",
        ordinal: 0,
        retired: false,
      },
    ],
  },
  {
    id: "m2",
    campaign_id: "l1",
    red_team_id: "team-b",
    max_active_environments: 1,
    environments: [
      {
        assignment_id: "a3",
        scenario_revision_id: "rev-1",
        ordinal: 0,
        retired: false,
      },
    ],
  },
];
async function setup(page: Page) {
  await mock(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({ json: { matches } }),
  );
  await page.route("**/v1/scenarios", (r) =>
    r.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户" },
          { revision_id: "rev-2", name: "订单服务" },
        ],
      },
    }),
  );
}
test("running campaign imports scenarios into selected Matches", async ({
  page,
}) => {
  await setup(page);
  let scenarios = [campaign.scenarios[0]];
  let version = 1;
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, version, scenarios } }),
  );
  let body: Record<string, unknown> | undefined;
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    expect(r.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    body = r.request().postDataJSON();
    scenarios = campaign.scenarios;
    version++;
    await r.fulfill({ json: { version, assignment_ids: ["new-a"] } });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "从全局赛题导入" });
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("checkbox", { name: /导入到 第一队/ }).check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toBeVisible();
  expect(body).toMatchObject({
    expected_version: 1,
    policy: "restore",
    match_ids: ["m1"],
    scenarios: [campaign.scenarios[1]],
  });
  expect(body?.idempotency_key).toEqual(expect.any(String));
});
for (const policy of ["keep", "hide"]) {
  test(`removal offers ${policy} policy without deleting global revisions`, async ({
    page,
  }) => {
    await setup(page);
    let scenarios = campaign.scenarios;
    let retired: unknown[] = [];
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({
        json: { ...campaign, scenarios, retired_scenarios: retired },
      }),
    );
    let body: Record<string, unknown> | undefined;
    await page.route("**/v1/campaigns/l1/scenarios/retire", async (r) => {
      body = r.request().postDataJSON();
      scenarios = [campaign.scenarios[0]];
      retired = [{ ...campaign.scenarios[1], cleanup_state: "pending" }];
      await r.fulfill({ json: { version: 2, assignment_ids: ["a2"] } });
    });
    await page.goto("/admin/campaigns/l1/challenges");
    await page
      .getByRole("row")
      .filter({ hasText: "订单服务" })
      .getByRole("button", { name: "移除赛题" })
      .click();
    const dialog = page.getByRole("dialog", { name: "移除 订单服务？" });
    if (policy === "hide")
      await dialog.getByRole("radio", { name: /不计成绩并隐藏历史/ }).check();
    await dialog.getByRole("button", { name: "确认移除" }).click();
    await expect(
      page.getByRole("cell", { name: "订单服务", exact: true }),
    ).toHaveCount(0);
    await expect(page.getByText(/订单服务 · 正在清理环境/)).toBeVisible();
    expect(body).toMatchObject({
      expected_version: 1,
      revision_id: "rev-2",
      policy,
    });
  });
}
test("active team blocks removal and preserves the scenario", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/scenarios/retire", (r) =>
    r.fulfill({
      status: 409,
      json: {
        error: "scenario is being played",
        blockers: [{ match_id: "m1", assignment_id: "a1" }],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "移除赛题" }).first().click();
  const dialog = page.getByRole("dialog", { name: "移除 边界门户？" });
  await dialog.getByRole("button", { name: "确认移除" }).click();
  await expect(dialog.getByText("scenario is being played")).toBeVisible();
  await expect(dialog.getByText("第一队 · a1")).toBeVisible();
  await dialog.getByRole("button", { name: "取消" }).click();
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toBeVisible();
});
for (const state of ["committed", "open", "closed", "archived"]) {
  test(`scenario controls respect ${state} with teams`, async ({ page }) => {
    await setup(page);
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({ json: { ...campaign, state } }),
    );
    await page.goto("/admin/campaigns/l1/challenges");
    if (["committed", "open"].includes(state)) {
      await expect(
        page.getByRole("button", { name: "导入赛题" }),
      ).toBeEnabled();
      await expect(page.getByRole("button", { name: "移除赛题" })).toHaveCount(
        2,
      );
    } else {
      await expect(
        page.getByRole("button", { name: "导入赛题" }),
      ).toBeDisabled();
      await expect(page.getByRole("button", { name: "移除赛题" })).toHaveCount(
        0,
      );
    }
  });
}
test("re-import can start fresh and lost responses reuse the operation key", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        scenarios: [campaign.scenarios[0]],
        retired_scenarios: [
          { ...campaign.scenarios[1], cleanup_state: "complete" },
        ],
      },
    }),
  );
  const requests: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    requests.push(r.request().postDataJSON());
    await r.fulfill({ status: 503, json: { error: "response unavailable" } });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "从全局赛题导入" });
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("button", { name: "全选", exact: true }).click();
  await dialog.getByRole("radio", { name: /重新开始/ }).check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect(dialog.getByText("response unavailable")).toBeVisible();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect.poll(() => requests.length).toBe(2);
  expect(requests[0]).toEqual(requests[1]);
  expect(requests[0]).toMatchObject({
    policy: "fresh",
    match_ids: ["m1", "m2"],
  });
});
test("unfinished cleanup prevents selecting a retired revision", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        scenarios: [campaign.scenarios[0]],
        retired_scenarios: [
          { ...campaign.scenarios[1], cleanup_state: "pending" },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  await expect(
    page.getByRole("dialog").getByRole("checkbox", { name: /订单服务/ }),
  ).toBeDisabled();
});
test("new campaign selects global revisions without global management actions", async ({
  page,
}) => {
  await mock(page);
  await page.goto("/admin/campaigns/new");
  await expect(page.getByLabel("名称", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "导入赛题" })).toHaveCount(0);
});
