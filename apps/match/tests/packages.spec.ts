import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";

test("ready environment cannot download until administrator opens campaign", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, state: "committed" } }),
  );
  await page.goto("/match/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("button", { name: "全部打包 · ZIP", exact: true }),
  ).toBeDisabled();
  await expect(
    page.getByText("比赛尚未开放接入，请联系管理员开赛。"),
  ).toBeVisible();
});

for (const [label, filename] of [
  ["下载 WireGuard 配置", "wg0.conf"],
  ["下载 AGENTS.md", "AGENTS.md"],
  ["全部打包 · ZIP", "access-package.zip"],
  ["下载 WireGuard skill", "cyberfield-wireguard-SKILL.md"],
  ["下载 提交 flag skill", "cyberfield-submit-flag-SKILL.md"],
]) {
  test(`download selects ${filename}`, async ({ page }) => {
    await mock(page, "contestant");
    await page.route("**/v1/campaigns/l1", (route) =>
      route.fulfill({
        json: {
          ...campaign,
          window_open_at: "2020-01-01T00:00:00Z",
          window_close_at: "2099-01-01T00:00:00Z",
        },
      }),
    );
    await page.route("**/v1/contestant/assignments/a1/package", (route) =>
      route.fulfill({
        json: {
          wireguard_config: "fixture-profile",
          agents_md: "# Task\nAuthorized task",
          wireguard_skill_md: "# WireGuard",
          flag_skill_md: "# Submit",
          bundle_zip_base64: "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA==",
        },
      }),
    );
    await page.goto("/match/campaigns/l1/challenges/a1");
    const downloaded = page.waitForEvent("download");
    await page.getByRole("button", { name: label, exact: true }).click();
    expect((await downloaded).suggestedFilename()).toBe(filename);
  });
}

test("OAuth package download uses explicit provisioning then read-only GET", async ({
  page,
}) => {
  await mock(page, "contestant");
  const methods: string[] = [];
  await page.route("**/v1/contestant/assignments/a1/provision", (route) => {
    expect(route.request().headers()["authorization"]).toBeUndefined();
    expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    methods.push(route.request().method());
    return route.fulfill({ json: {} });
  });
  await page.route("**/v1/contestant/assignments/a1/package", (route) => {
    methods.push(route.request().method());
    return route.fulfill({ json: { agents_md: "# Task" } });
  });
  await page.goto("/match/campaigns/l1/challenges/a1");
  const download = page.waitForEvent("download");
  await page
    .getByRole("button", { name: "下载 AGENTS.md", exact: true })
    .click();
  await download;
  expect(methods).toEqual(["POST", "GET"]);
});
