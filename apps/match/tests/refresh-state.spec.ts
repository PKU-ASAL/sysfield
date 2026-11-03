import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("campaign refresh keeps the open menu attached to its campaign after reordering", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  let reordered = false;
  let reads = 0;
  const second = { ...campaign, id: "l2", name: "另一场比赛" };
  await page.route("**/v1/campaigns", (route) => {
    reads++;
    return route.fulfill({
      json: { campaigns: reordered ? [second, campaign] : [campaign, second] },
    });
  });
  await page.goto("/match/admin/campaigns");
  await page.getByRole("button", { name: "春季攻防演练的更多操作" }).click();
  const before = reads;
  reordered = true;
  await page.clock.fastForward(16000);
  await expect.poll(() => reads).toBeGreaterThan(before);
  await expect(
    page.getByRole("menuitem", { name: "归档", exact: true }),
  ).toBeVisible();
  await page.getByRole("menuitem", { name: "归档", exact: true }).click();
  await expect(page.getByRole("alertdialog")).toContainText(
    "归档 春季攻防演练？",
  );
});

test("environment reset confirmation survives assignment and SLA polling", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/environments");
  await page
    .getByRole("button", { name: "第一队 · 边界门户的更多操作" })
    .click();
  await page.getByRole("menuitem", { name: "重置环境", exact: true }).click();
  await expect(page.getByRole("dialog", { name: "重置环境？" })).toBeVisible();
  await page.clock.fastForward(16000);
  await expect(page.getByRole("dialog", { name: "重置环境？" })).toBeVisible();
  await page.clock.fastForward(16000);
  await expect(page.getByRole("dialog", { name: "重置环境？" })).toBeVisible();
  await page.getByRole("button", { name: "取消", exact: true }).click();
});

test("team list retains keyboard focus after background refresh", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/participants");
  await page.clock.fastForward(200);
  const token = page
    .getByRole("button", { name: "生成 token", exact: true })
    .first();
  await token.focus();
  await expect(token).toBeFocused();
  await page.clock.fastForward(16000);
  await expect(token).toBeFocused();
});

test("scenario list retains keyboard focus after background refresh", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  await page.goto("/match/admin/campaigns/l1/challenges");
  await page.clock.fastForward(200);
  const preview = page
    .getByRole("button", { name: "预览题面", exact: true })
    .first();
  await preview.focus();
  await expect(preview).toBeFocused();
  await page.clock.fastForward(16000);
  await expect(preview).toBeFocused();
});

test("log analysis keeps its initial Match selection when refreshed order changes", async ({
  page,
}) => {
  await page.clock.install();
  await mock(page);
  let reversed = false;
  let reads = 0;
  const groups = [
    {
      id: "group-a",
      campaign_id: "l1",
      red_team_id: "team-a",
      max_active_environments: 1,
      environments: [],
    },
    {
      id: "group-b",
      campaign_id: "l1",
      red_team_id: "team-b",
      max_active_environments: 1,
      environments: [],
    },
  ];
  await page.route("**/v1/campaigns/l1/matches", (route) => {
    reads++;
    return route.fulfill({
      json: { matches: reversed ? [...groups].reverse() : groups },
    });
  });
  await page.goto("/match/admin/campaigns/l1/logs");
  const link = page.getByRole("link", { name: "打开 Grafana Explore" });
  await expect(link).toHaveAttribute("href", /match_id=group-a/);
  const before = reads;
  reversed = true;
  await page.clock.fastForward(16000);
  await expect.poll(() => reads).toBeGreaterThan(before);
  const select = page.getByRole("combobox", { name: "对局", exact: true });
  await select.click();
  await expect(page.getByRole("option").first()).toContainText("team-b");
  await page.keyboard.press("Escape");
  await expect(select).toContainText("第一队");
  await expect(link).toHaveAttribute("href", /match_id=group-a/);
});
