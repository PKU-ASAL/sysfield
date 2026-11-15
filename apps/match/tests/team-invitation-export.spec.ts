import { test, expect } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { mock, campaign } from "./fixtures";

test("background roster refresh disables export until current team details arrive", async ({
  page,
}) => {
  await mock(page);
  let reads = 0;
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  await page.route("**/v1/campaigns/l1", async (r) => {
    reads++;
    if (reads > 1) await gate;
    return r.fulfill({
      json: {
        ...campaign,
        teams: [
          {
            id: "team-a",
            name: reads > 1 ? "更新队名" : "第一队",
            email: "a@example.com",
            activated: false,
          },
        ],
      },
    });
  });
  await page.clock.install();
  await page.goto("/admin/campaigns/l1/participants");
  const exportButton = page.getByRole("button", { name: /导出激活链接/ });
  await page
    .getByRole("checkbox", { name: "选择 第一队", exact: true })
    .check();
  await expect(exportButton).toBeEnabled();
  await page.clock.fastForward(16000);
  await expect.poll(() => reads).toBe(2);
  await expect(exportButton).toBeDisabled();
  release();
  await expect(page.getByText("更新队名", { exact: true })).toBeVisible();
  await expect(exportButton).toBeEnabled();
});

test("preview creates nothing; import returns hidden invitations to the roster and exports all rows", async ({
  page,
}) => {
  await mock(page);
  let imported = false;
  let writes = 0;
  const teams = Array.from({ length: 14 }, (_, i) => ({
    id: `t-${i}`,
    name: i === 0 ? "=SUM(1,2)" : `队伍${i}`,
    email: i === 0 ? 'a"b@example.com' : "",
    activated: false,
  }));
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, teams: imported ? teams : [] } }),
  );
  await page.route("**/v1/campaigns/l1/teams/import/preview", (r) =>
    r.fulfill({ json: { rows: teams } }),
  );
  await page.route("**/v1/campaigns/l1/teams/import", (r) => {
    writes++;
    imported = true;
    return r.fulfill({
      json: {
        campaign_id: "l1",
        total: teams.length,
        imported: teams.length,
        invitations: Object.fromEntries(
          teams.map((t) => [t.id, `test-invite-${t.id}`]),
        ),
      },
    });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page.getByLabel("上传文件").setInputFiles({
    name: "teams.csv",
    mimeType: "text/csv",
    buffer: Buffer.from("队名,邮箱\n队伍0,\n"),
  });
  await page.getByRole("button", { name: "预览导入" }).click();
  await expect(
    page.getByRole("dialog").getByRole("cell", { name: "队伍13", exact: true }),
  ).toBeVisible();
  expect(writes).toBe(0);
  await page.getByRole("button", { name: "完成导入", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "批量导入队伍" })).toHaveCount(
    0,
  );
  await expect(
    page.getByRole("cell", { name: 'a"b@example.com', exact: true }),
  ).toBeVisible();
  await expect(page.getByText(/test-invite/)).toHaveCount(0);
  const first = page
    .getByRole("row")
    .filter({ has: page.getByText("t-0", { exact: true }) });
  await first.getByRole("button", { name: "显示邀请链接" }).click();
  await expect(first.getByText(/test-invite-t-0/)).toBeVisible();
  expect(
    await page.evaluate(() =>
      JSON.stringify({
        local: { ...localStorage },
        session: { ...sessionStorage },
      }),
    ),
  ).not.toContain("test-invite");
  let batches = 0;
  await page.route("**/v1/campaigns/l1/teams/invitations", (r) => {
    const ids = r.request().postDataJSON().team_ids as string[];
    batches++;
    return r.fulfill({
      json: {
        issued: teams
          .filter((t) => ids.includes(t.id))
          .map((t) => ({
            team_id: t.id,
            name: t.name,
            email: t.email,
            invitation: `batch-${batches}-${t.id}`,
            expires_at: "2099-01-01T00:00:00Z",
          })),
        skipped: [],
      },
    });
  });
  await page.getByRole("button", { name: /选择全部筛选结果/ }).click();
  const pending = page.waitForEvent("download");
  await page.getByRole("button", { name: /导出激活链接/ }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认", exact: true })
    .click();
  const csv = await readFile((await (await pending).path())!, "utf8");
  expect(csv).toContain("队伍ID,队伍名,邮箱,激活邀请链接");
  expect(csv).toContain('"\'=SUM(1,2)","a""b@example.com"');
  expect(csv).toContain("batch-1-t-13");
  expect(csv).not.toContain("test-invite");
  expect(writes).toBe(1);
  await page.reload();
  await page.getByPlaceholder("筛选队伍名称").fill("队伍1");
  await page.getByRole("button", { name: /选择全部筛选结果/ }).click();
  const afterReload = page.waitForEvent("download");
  await page.getByRole("button", { name: /导出激活链接/ }).click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认", exact: true })
    .click();
  const second = await readFile((await (await afterReload).path())!, "utf8");
  expect(second).toContain("batch-2-t-13");
  expect(second).not.toContain("t-0,");
  expect(batches).toBe(2);
});

test("partial import keeps successful invitations; leaving the roster discards them", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/teams/import", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        total: 2,
        imported: 1,
        failures: ["第 2 行：队名重复"],
        invitations: { "team-a": "partial-invite" },
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page.getByLabel("队伍名单").fill("第一队,\n重复队,\n");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "完成导入" }).click();
  const dialog = page.getByRole("dialog", { name: "批量导入队伍" });
  await expect(dialog).toContainText("第 2 行：队名重复");
  await dialog.getByRole("button", { name: "完成", exact: true }).click();
  await page.getByRole("button", { name: "显示邀请链接" }).click();
  await expect(page.getByText(/partial-invite/)).toBeVisible();
  await page.getByRole("link", { name: "对局", exact: true }).click();
  await page.getByRole("link", { name: "队伍", exact: true }).click();
  await expect(page.getByText("原链接不可读取")).toBeVisible();
  await expect(page.getByText(/partial-invite/)).toHaveCount(0);
});

test("administrator standings and trend use explicit server team names", async ({
  page,
}) => {
  await mock(page);
  await page.route(/\/v1\/scoreboard\/snapshot(?:\?.*)?$/, (route) =>
    route.fulfill({
      json: {
        snapshot_at: "2026-11-15T00:00:00Z",
        campaign_id: "l1",
        standings: [
          {
            pos: 1,
            name: "第一队",
            team_id: "team-a",
            team_name: "第一队",
            campaign_id: "l1",
            score: 10,
            members: [],
          },
        ],
        series: [
          {
            name: "第一队",
            team_id: "team-a",
            team_name: "第一队",
            campaign_id: "l1",
            points: [{ t: 1700000000, score: 10 }],
          },
        ],
      },
    }),
  );
  await page.goto("/admin/campaigns/l1/scoreboard");
  await expect(
    page.getByRole("cell", { name: "第一队", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("[l1] team-a", { exact: true })).toHaveCount(0);
  await page.goto("/admin/scoreboard");
  await expect(
    page.getByRole("cell", { name: "第一队", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("[l1] team-a", { exact: true })).toHaveCount(0);
});

test("export waits for the imported roster and preserves invitations across a failed refresh", async ({
  page,
}) => {
  await mock(page);
  let imported = false;
  let failRefresh = true;
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const added = {
    id: "team-b",
    name: "第二队",
    email: "b@example.com",
    activated: false,
  };
  await page.route("**/v1/campaigns/l1", async (r) => {
    if (imported && failRefresh) {
      await gate;
      failRefresh = false;
      return r.fulfill({ status: 503, json: { error: "名单同步暂不可用" } });
    }
    return r.fulfill({
      json: {
        ...campaign,
        teams: imported ? [...campaign.teams, added] : campaign.teams,
      },
    });
  });
  await page.route("**/v1/campaigns/l1/teams/import", (r) => {
    imported = true;
    return r.fulfill({
      json: {
        campaign_id: "l1",
        imported: 1,
        total: 1,
        invitations: { "team-b": "retained-invite" },
      },
    });
  });
  await page.goto("/admin/campaigns/l1/participants");
  await page.getByRole("button", { name: "添加队伍" }).click();
  await page.getByRole("menuitem", { name: "批量导入" }).click();
  await page.getByLabel("队伍名单").fill("第二队,b@example.com");
  await page.getByRole("button", { name: "预览导入" }).click();
  await page.getByRole("button", { name: "完成导入" }).click();
  await expect(page.getByRole("dialog", { name: "批量导入队伍" })).toHaveCount(
    0,
  );
  const exportButton = page.getByRole("button", { name: /导出激活链接/ });
  await expect(exportButton).toBeDisabled();
  release();
  await expect(
    page.getByText("名单同步暂不可用", { exact: true }),
  ).toBeVisible();
  await expect(exportButton).toBeDisabled();
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await expect(page.getByRole("cell", { name: "b@example.com" })).toBeVisible();
  await page
    .getByRole("checkbox", { name: "选择 第二队", exact: true })
    .check();
  await expect(exportButton).toBeEnabled();
  await page.route("**/v1/campaigns/l1/teams/invitations", (r) =>
    r.fulfill({
      json: {
        issued: [
          {
            team_id: "team-b",
            name: "第二队",
            email: "b@example.com",
            invitation: "fresh-invite",
            expires_at: "2099-01-01T00:00:00Z",
          },
        ],
        skipped: [],
      },
    }),
  );
  const download = page.waitForEvent("download");
  await exportButton.click();
  await page
    .getByRole("alertdialog")
    .getByRole("button", { name: "确认", exact: true })
    .click();
  expect(await readFile((await (await download).path())!, "utf8")).toContain(
    "fresh-invite",
  );
});
