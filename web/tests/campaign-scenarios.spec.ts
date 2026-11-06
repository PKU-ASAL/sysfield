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
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("checkbox", { name: "第一队", exact: true }).check();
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
      await dialog
        .getByRole("radio", { name: "不计成绩", exact: true })
        .check();
    await dialog.getByRole("button", { name: "确认移除" }).click();
    const cleaningRow = page.getByRole("row").filter({ hasText: "订单服务" });
    await expect(cleaningRow.getByRole("status")).toHaveText("移除中…");
    await expect(
      cleaningRow.getByRole("button", { name: "移除赛题" }),
    ).toHaveCount(0);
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
        error: "赛题环境尚未停止或清理完成，无法移除",
        blockers: [{ match_id: "m1", assignment_id: "a1" }],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "移除赛题" }).first().click();
  const dialog = page.getByRole("dialog", { name: "移除 边界门户？" });
  await dialog.getByRole("button", { name: "确认移除" }).click();
  await expect(
    dialog.getByText("赛题环境尚未停止或清理完成，无法移除"),
  ).toBeVisible();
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
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: matches.map((m) => ({
          ...m,
          environments: [
            ...m.environments,
            {
              assignment_id: `old-${m.id}`,
              scenario_revision_id: "rev-2",
              ordinal: 1,
              retired: true,
            },
          ],
        })),
      },
    }),
  );
  const requests: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    requests.push(r.request().postDataJSON());
    await r.fulfill({ status: 503, json: { error: "服务暂不可用" } });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("button", { name: "全选", exact: true }).click();
  await dialog.getByRole("radio", { name: /重新开始/ }).check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  await expect(dialog.getByText("服务暂不可用", { exact: true })).toBeVisible();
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
test("new campaign returns to the catalog with the start action available", async ({
  page,
}) => {
  await mock(page);
  let created = false;
  const newCampaign = { ...campaign, name: "新建测试比赛", state: "committed" };
  await page.route("**/v1/campaigns", (route) => {
    if (route.request().method() === "POST") {
      created = true;
      return route.fulfill({
        status: 201,
        json: { campaign_id: newCampaign.id },
      });
    }
    return route.fulfill({
      json: { campaigns: created ? [newCampaign] : [] },
    });
  });
  await page.goto("/admin/campaigns");
  await page.getByRole("link", { name: "新建比赛" }).click();
  await expect(page.getByLabel("名称", { exact: true })).toBeVisible();
  await expect(page.getByRole("button", { name: "导入赛题" })).toHaveCount(0);
  await page.getByLabel("名称", { exact: true }).fill(newCampaign.name);
  await page.getByRole("checkbox").first().check();
  await page.getByRole("button", { name: "建赛", exact: true }).click();
  await expect(page).toHaveURL(/\/admin\/campaigns$/);
  await expect(
    page.getByRole("link", { name: newCampaign.name, exact: true }),
  ).toBeVisible();
  await page
    .getByRole("button", { name: `${newCampaign.name}的更多操作` })
    .click();
  await expect(
    page.getByRole("menuitem", { name: "开赛", exact: true }),
  ).toBeEnabled();
});

test("cleanup remains in the scenario table without a separate removed list", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        scenarios: [{ ...campaign.scenarios[1], ordinal: 1 }],
        retired_scenarios: [
          { ...campaign.scenarios[0], ordinal: 0, cleanup_state: "pending" },
          {
            revision_id: "rev-old",
            display_name: "旧赛题",
            ordinal: 2,
            cleanup_state: "complete",
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  const row = page.getByRole("row").filter({ hasText: "边界门户" });
  await expect(row.getByRole("status")).toHaveText("移除中…");
  await expect(row.getByRole("button", { name: "移除赛题" })).toHaveCount(0);
  await expect(page.getByRole("heading", { name: "已移除赛题" })).toHaveCount(
    0,
  );
  await expect(page.getByText("旧赛题")).toHaveCount(0);
});

test("history options depend on selected scenarios and target Matches", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          {
            ...matches[0],
            environments: [
              ...matches[0].environments,
              {
                assignment_id: "old",
                scenario_revision_id: "rev-2",
                ordinal: 1,
                retired: true,
              },
            ],
          },
          matches[1],
        ],
      },
    }),
  );
  let body: Record<string, unknown> | undefined;
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    body = r.request().postDataJSON();
    await r.fulfill({ json: { version: 2, assignment_ids: [] } });
  });
  // rev-2 is already back in the campaign, but m1 still has its retired environment.
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: "team-b", exact: true }).check();
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: "第一队", exact: true }).check();
  await expect(
    dialog.getByRole("radio", { name: "恢复进度和成绩" }),
  ).toBeChecked();
  await dialog.getByRole("radio", { name: /重新开始/ }).check();
  await dialog.getByRole("checkbox", { name: "第一队", exact: true }).uncheck();
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("button", { name: "确认导入" }).click();
  expect(body).toMatchObject({ policy: "restore", match_ids: ["m2"] });
});

test("first-time imports have concise allocation labels without history controls", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, scenarios: [campaign.scenarios[0]] } }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await expect(dialog.getByRole("group", { name: "分配队伍" })).toBeVisible();
  await expect(
    dialog.getByText(/导入到|重新导入已移除版本|不会恢复旧环境/),
  ).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("button", { name: "全选", exact: true }).click();
  await expect(
    dialog.getByRole("checkbox", { name: "第一队", exact: true }),
  ).toBeChecked();
  await expect(
    dialog.getByRole("checkbox", { name: "team-b", exact: true }),
  ).toBeChecked();
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("button", { name: "取消全选", exact: true }).click();
  await expect(
    dialog.getByRole("checkbox", { name: "第一队", exact: true }),
  ).not.toBeChecked();
  await expect(
    dialog.getByRole("checkbox", { name: "team-b", exact: true }),
  ).not.toBeChecked();
  await dialog.getByRole("checkbox", { name: "第一队", exact: true }).check();
  await dialog.getByRole("button", { name: "全选", exact: true }).click();
  await expect(
    dialog.getByRole("checkbox", { name: "team-b", exact: true }),
  ).toBeChecked();
  await dialog.getByRole("checkbox", { name: "team-b", exact: true }).uncheck();
  await expect(
    dialog.getByRole("button", { name: "全选", exact: true }),
  ).toBeVisible();
});

test("campaign without Matches hides allocation and still imports for future enrollment", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({ json: { matches: [] } }),
  );
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: { ...campaign, teams: [], scenarios: [campaign.scenarios[0]] },
    }),
  );
  let body: Record<string, unknown> | undefined;
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    body = r.request().postDataJSON();
    await r.fulfill({ json: { version: 2, assignment_ids: [] } });
  });
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(dialog.getByRole("group", { name: "分配队伍" })).toHaveCount(0);
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("button", { name: "确认导入" }).click();
  expect(body).toMatchObject({ match_ids: [], policy: "restore" });
});

test("pending removal keeps its ordinal and disappears after cleanup polling", async ({
  page,
}) => {
  await page.clock.install();
  await setup(page);
  let complete = false;
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        scenarios: [{ ...campaign.scenarios[1], ordinal: 1 }],
        retired_scenarios: [
          {
            ...campaign.scenarios[0],
            ordinal: 0,
            cleanup_state: complete ? "complete" : "pending",
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  const rows = page.getByRole("table").getByRole("row");
  await expect(rows.nth(1).getByRole("cell").first()).toHaveText("边界门户");
  await expect(
    rows.nth(1).getByRole("button", { name: "预览题面" }),
  ).toBeVisible();
  await expect(rows.nth(1).getByRole("status")).toHaveText("移除中…");
  complete = true;
  const refreshed = page.waitForResponse(
    (r) => new URL(r.url()).pathname === "/v1/campaigns/l1",
  );
  await page.clock.fastForward(16_000);
  await refreshed;
  await expect(
    page.getByRole("cell", { name: "边界门户", exact: true }),
  ).toHaveCount(0);
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toBeVisible();
});

test("adversarial import is keyboard accessible and fits a narrow dialog", async ({
  page,
}) => {
  await setup(page);
  await page.setViewportSize({ width: 375, height: 812 });
  const longName = "一个很长的赛题名称用于窄屏测试".repeat(3);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        scenarios: [campaign.scenarios[0]],
      },
    }),
  );
  await page.route("**/v1/scenarios", (r) =>
    r.fulfill({
      json: { scenarios: [{ revision_id: "rev-2", name: longName }] },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  const checkbox = dialog.getByRole("checkbox", {
    name: new RegExp(`^${longName} 后端未声明`),
  });
  await checkbox.focus();
  await page.keyboard.press("Space");
  await expect(checkbox).toBeChecked();
  await expect(dialog.getByRole("group", { name: "分配对局" })).toHaveCount(0);
  await expect
    .poll(() => dialog.evaluate((el) => el.scrollWidth <= el.clientWidth))
    .toBe(true);
  const bounds = await dialog.boundingBox();
  expect(bounds!.x).toBeGreaterThanOrEqual(0);
  expect(bounds!.x + bounds!.width).toBeLessThanOrEqual(375);
});

for (const blueTeam of [undefined, "blue"]) {
  test(`import rejects overlapping scenario selections for ${blueTeam ? "a red/blue pair" : "a team"}`, async ({
    page,
  }) => {
    await setup(page);
    await page.route("**/v1/campaigns/l1/matches", (r) =>
      r.fulfill({
        json: {
          matches: [
            { ...matches[0], blue_team_id: blueTeam },
            { ...matches[1], environments: [] },
          ],
        },
      }),
    );
    await page.goto("/admin/campaigns/l1/challenges");
    await page.getByRole("button", { name: "导入赛题" }).click();
    const dialog = page.getByRole("dialog", { name: "导入赛题" });
    await dialog.getByRole("checkbox", { name: /边界门户/ }).check();
    await dialog.getByRole("checkbox", { name: "team-b", exact: true }).check();
    await expect(
      dialog.getByRole("button", { name: "确认导入" }),
    ).toBeEnabled();
    const occupied = dialog.getByRole("checkbox", {
      name: blueTeam ? "第一队 / blue" : "第一队",
      exact: true,
    });
    await occupied.check();
    await expect(
      dialog.getByRole("button", { name: "确认导入" }),
    ).toBeDisabled();
    await expect(
      dialog.getByText("所选队伍已分配部分赛题，请调整选择。"),
    ).toBeVisible();
    await occupied.uncheck();
    await expect(
      dialog.getByRole("button", { name: "确认导入" }),
    ).toBeEnabled();
    await occupied.check();
    await dialog.getByRole("checkbox", { name: /边界门户/ }).uncheck();
    await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
    await expect(
      dialog.getByRole("button", { name: "确认导入" }),
    ).toBeEnabled();
    await expect(
      dialog.getByText("所选队伍已分配部分赛题，请调整选择。"),
    ).toHaveCount(0);
  });
}

test("retirement previews only current environments and links server blockers", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          ...matches,
          {
            ...matches[0],
            id: "historic",
            environments: [
              {
                assignment_id: "old",
                scenario_revision_id: "rev-1",
                retired: true,
                ordinal: 0,
              },
            ],
          },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/scenarios/retire", (r) =>
    r.fulfill({
      status: 409,
      json: {
        error: "环境尚未停止",
        blockers: [{ match_id: "m1", assignment_id: "a1" }],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "移除赛题" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toContainText("影响 2 个对局、2 个当前环境");
  await expect(dialog).toContainText("继续计入排行榜");
  await dialog.getByRole("radio", { name: "不计成绩", exact: true }).check();
  await expect(dialog).toContainText("不再计入排行榜");
  await dialog.getByRole("button", { name: "确认移除" }).click();
  await expect(
    dialog.getByRole("link", { name: /查看环境 a1/ }),
  ).toHaveAttribute("href", "/admin/campaigns/l1/environments/a1");
});

test("retirement cannot submit an unknown impact when matches fail to load", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({ status: 503, json: { error: "读取失败" } }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "移除赛题" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog.getByRole("button", { name: "确认移除" })).toBeDisabled();
  await expect(dialog).not.toContainText("影响 0 个对局");
});

test("offensive import distinguishes roster-only and selected Match environments", async ({
  page,
}) => {
  await setup(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, scenarios: [campaign.scenarios[0]] } }),
  );
  await page.goto("/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(dialog).toContainText("当前对局不新增环境");
  await dialog.getByRole("checkbox", { name: "第一队", exact: true }).check();
  await expect(dialog).toContainText("为 1 个对局新增 1 个休眠环境");
});
