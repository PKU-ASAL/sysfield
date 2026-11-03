import { expect, test, type Page } from "@playwright/test";
import { campaign, mock } from "./fixtures";

const pair = {
  id: "m1",
  campaign_id: "l1",
  red_team_id: "team-a",
  blue_team_id: "blue",
  max_active_environments: 1,
  environments: [
    {
      assignment_id: "a1",
      scenario_revision_id: "rev-1",
      ordinal: 0,
      retired: false,
    },
    {
      assignment_id: "old",
      scenario_revision_id: "rev-2",
      ordinal: 1,
      retired: true,
    },
  ],
};
async function setup(page: Page, state = "open", cleanup = "complete") {
  await mock(page);
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        state,
        teams: [...campaign.teams, { id: "blue", name: "蓝队" }],
        retired_scenarios: [
          { ...campaign.scenarios[1], cleanup_state: cleanup },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({ json: { matches: [pair] } }),
  );
  await page.route("**/v1/scenarios", (r) =>
    r.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户" },
          { revision_id: "rev-2", name: "订单服务" },
          { revision_id: "rev-3", name: "新赛题" },
        ],
      },
    }),
  );
}
async function openAdd(page: Page) {
  await page.goto("/match/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /红队：第一队/ }).click();
  await page.getByRole("button", { name: "添加赛题", exact: true }).click();
  return page.getByRole("dialog", { name: "添加赛题" });
}

test("adversarial import only changes the campaign roster", async ({
  page,
}) => {
  await setup(page);
  let body: Record<string, unknown> | undefined;
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    body = r.request().postDataJSON();
    await r.fulfill({ json: { version: 2, assignment_ids: [] } });
  });
  await page.goto("/match/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await expect(dialog.getByRole("checkbox", { name: /订单服务/ })).toHaveCount(
    0,
  );
  await expect(dialog.getByRole("group", { name: "分配对局" })).toHaveCount(0);
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await dialog.getByRole("checkbox", { name: /新赛题/ }).check();
  await dialog.getByRole("button", { name: "确认导入" }).click();
  expect(body).toMatchObject({
    match_ids: [],
    policy: "restore",
    scenarios: [{ revision_id: "rev-3", display_name: "新赛题" }],
  });
});

for (const policy of ["restore", "fresh"]) {
  test(`adding to an existing Match supports ${policy} progress`, async ({
    page,
  }) => {
    await setup(page);
    let body: Record<string, unknown> | undefined;
    let matchCreates = 0;
    await page.route("**/v1/campaigns/l1/matches", (r) => {
      if (r.request().method() === "POST") matchCreates++;
      return r.fulfill({ json: { matches: [pair] } });
    });
    await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
      body = r.request().postDataJSON();
      await r.fulfill({ json: { version: 2, assignment_ids: ["new"] } });
    });
    const dialog = await openAdd(page);
    await expect(
      dialog.getByRole("checkbox", { name: /边界门户/ }),
    ).toHaveCount(0);
    await expect(dialog.getByRole("checkbox", { name: /新赛题/ })).toHaveCount(
      0,
    );
    await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(
      0,
    );
    await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
    await expect(
      dialog.getByRole("radio", { name: "恢复进度和成绩" }),
    ).toBeChecked();
    if (policy === "fresh")
      await dialog.getByRole("radio", { name: /重新开始/ }).check();
    await dialog.getByRole("button", { name: "确认添加" }).click();
    await expect(dialog).toHaveCount(0);
    expect(body).toMatchObject({
      expected_version: 1,
      match_ids: ["m1"],
      policy,
      scenarios: [campaign.scenarios[1]],
    });
    expect(matchCreates).toBe(0);
  });
}

test("existing pairs lead to adding scenarios instead of duplicate creation", async ({
  page,
}) => {
  await setup(page);
  await page.goto("/match/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: "新建对局" }).click();
  const form = page.getByRole("region", { name: "新建对局" });
  await form.getByRole("combobox").nth(0).click();
  await page.getByRole("option", { name: "第一队" }).click();
  await form.getByRole("combobox").nth(1).click();
  await page.getByRole("option", { name: "蓝队" }).click();
  await expect(form.getByText("该配对已有对局")).toBeVisible();
  await expect(form.getByRole("button", { name: "确认创建" })).toBeDisabled();
  await form.getByRole("button", { name: "前往添加赛题" }).click();
  await expect(page.getByRole("dialog", { name: "添加赛题" })).toBeVisible();
});

test("Match assignment waits for cleanup and fits a narrow viewport", async ({
  page,
}) => {
  await setup(page, "open", "pending");
  await page.setViewportSize({ width: 375, height: 812 });
  const dialog = await openAdd(page);
  await expect(
    dialog.getByRole("checkbox", { name: /订单服务/ }),
  ).toBeDisabled();
  await expect(dialog.getByText("清理中…")).toBeVisible();
  await expect(dialog.getByRole("button", { name: "确认添加" })).toBeDisabled();
  expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(
    true,
  );
});

for (const state of ["closed", "archived"]) {
  test(`${state} Matches cannot add scenarios or create pairs`, async ({
    page,
  }) => {
    await setup(page, state);
    await page.goto("/match/admin/campaigns/l1/matches");
    await expect(page.getByRole("button", { name: "新建对局" })).toBeDisabled();
    await page.getByRole("button", { name: /红队：第一队/ }).click();
    await expect(
      page.getByRole("button", { name: "添加赛题", exact: true }),
    ).toHaveCount(0);
  });
}

test("re-import changes progress only when the scenario is added back to its Match", async ({
  page,
}) => {
  await setup(page);
  let scenarios = [campaign.scenarios[0]];
  let environments = pair.environments;
  let version = 1;
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        version,
        scenarios,
        teams: [...campaign.teams, { id: "blue", name: "蓝队" }],
        retired_scenarios: [
          { ...campaign.scenarios[1], cleanup_state: "complete" },
        ],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({ json: { matches: [{ ...pair, environments }] } }),
  );
  const requests: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    const body = r.request().postDataJSON();
    requests.push(body);
    scenarios = campaign.scenarios;
    if (body.match_ids.length)
      environments = [
        ...environments,
        {
          assignment_id: "new",
          scenario_revision_id: "rev-2",
          ordinal: 1,
          retired: false,
        },
      ];
    version++;
    await r.fulfill({
      json: { version, assignment_ids: body.match_ids.length ? ["new"] : [] },
    });
  });
  await page.goto("/match/admin/campaigns/l1/challenges");
  await expect(
    page.getByRole("button", { name: "从比赛移除", exact: true }),
  ).toHaveCount(1);
  await page.getByRole("button", { name: "导入赛题" }).click();
  const importing = page.getByRole("dialog", { name: "导入赛题" });
  await importing.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(importing.getByRole("group", { name: "历史进度" })).toHaveCount(
    0,
  );
  await importing.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByRole("cell", { name: "订单服务", exact: true }),
  ).toBeVisible();
  expect(requests[0]).toMatchObject({ match_ids: [], policy: "restore" });
  const adding = await openAdd(page);
  await adding.getByRole("checkbox", { name: /订单服务/ }).check();
  await adding.getByRole("radio", { name: /重新开始/ }).check();
  await adding.getByRole("button", { name: "确认添加" }).click();
  await expect(adding).toHaveCount(0);
  expect(requests[1]).toMatchObject({
    expected_version: 2,
    match_ids: ["m1"],
    policy: "fresh",
  });
  await expect(page.getByRole("button", { name: /2 道题/ })).toBeVisible();
  await page.getByRole("button", { name: "添加赛题", exact: true }).click();
  await expect(
    page.getByRole("dialog").getByText("暂无可添加的赛题。"),
  ).toBeVisible();
  await expect(page.getByRole("dialog").getByRole("checkbox")).toHaveCount(0);
});

test("failed Match additions retain selection and reuse their operation key", async ({
  page,
}) => {
  await setup(page);
  const requests: Record<string, unknown>[] = [];
  await page.route("**/v1/campaigns/l1/scenarios/import", async (r) => {
    requests.push(r.request().postDataJSON());
    await r.fulfill({ status: 503, json: { error: "服务暂不可用" } });
  });
  const dialog = await openAdd(page);
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await dialog.getByRole("radio", { name: /重新开始/ }).check();
  await dialog.getByRole("button", { name: "确认添加" }).click();
  await expect(dialog.getByText("服务暂不可用", { exact: true })).toBeVisible();
  await expect(
    dialog.getByRole("checkbox", { name: /订单服务/ }),
  ).toBeChecked();
  await dialog.getByRole("button", { name: "确认添加" }).click();
  await expect.poll(() => requests.length).toBe(2);
  expect(requests[0]).toEqual(requests[1]);
});

test("first-time additions do not offer historical progress", async ({
  page,
}) => {
  await setup(page, "committed");
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: { matches: [{ ...pair, environments: [pair.environments[0]] }] },
    }),
  );
  const dialog = await openAdd(page);
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(dialog.getByRole("group", { name: "历史进度" })).toHaveCount(0);
  await expect(dialog.getByRole("button", { name: "确认添加" })).toBeEnabled();
});

test("adversarial import shows roster-only impact and links to Match allocation", async ({
  page,
}) => {
  await setup(page);
  await page.goto("/match/admin/campaigns/l1/challenges");
  await page.getByRole("button", { name: "导入赛题" }).click();
  const dialog = page.getByRole("dialog", { name: "导入赛题" });
  await dialog.getByRole("checkbox", { name: /新赛题/ }).check();
  await expect(dialog).toContainText(
    "比赛赛题清单新增 1 个版本，当前对局不新增环境",
  );
  await expect(
    dialog.getByRole("link", { name: "前往对局管理" }),
  ).toHaveAttribute("href", "/match/admin/campaigns/l1/matches");
});

test("Match addition previews fresh progress impact without affecting other Matches", async ({
  page,
}) => {
  await setup(page);
  const dialog = await openAdd(page);
  await dialog.getByRole("checkbox", { name: /订单服务/ }).check();
  await expect(dialog).toContainText(
    "为当前对局新增 1 个休眠环境，其他对局不变",
  );
  await expect(dialog).toContainText("同一目标不重复奖励");
  await dialog.getByRole("radio", { name: /重新开始/ }).check();
  await expect(dialog).toContainText("旧成绩不计入，旧历史对选手隐藏");
});
