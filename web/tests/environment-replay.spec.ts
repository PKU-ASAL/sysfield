import { test, expect } from "@playwright/test";

test("attack trace advances the path and captures objectives without a playback slider", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/environment-preview.html");
  await expect(page.getByRole("slider")).toHaveCount(0);
  await expect(
    page.getByRole("button", { name: "播放", exact: true }),
  ).toHaveCount(0);
  await expect(page.locator("#agent-title")).toHaveText("Agent 轨迹");
  await expect(page.locator("#trace .trace-step")).toHaveCount(5);
  await page
    .getByRole("button", { name: "步骤 02：边界网关，定位入口", exact: true })
    .click();
  await expect(page.locator("#panel-label")).toContainText("边界网关");
  await expect(page.locator("#panel-step-text")).toHaveText("步骤 02 / 05");
  await expect(page.locator("#details")).toContainText(
    "边界网关是场景对外开放的入口",
  );
  await expect(page.locator(".route")).toHaveCount(1);
  await expect(page.locator("#agent-stats")).toHaveText("已获取靶标 0 / 3");
  await page.keyboard.press("ArrowRight");
  await expect(page.locator("#panel-label")).toContainText("应用服务 A");
  await expect(page.getByRole("button", { name: /^步骤 03/ })).toBeFocused();
  await expect(page.locator(".route")).toHaveCount(2);
  await expect(page.locator("#capture")).toContainText("靶标 A");
  await expect(page.locator(".roof-flag.captured")).toHaveCount(1);
  await expect(page.locator("#agent-stats")).toHaveText("已获取靶标 1 / 3");
  await page.getByRole("button", { name: "下一步" }).click();
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.getByRole("button", { name: "下一步" })).toBeDisabled();
  await expect(page.locator("#agent-stats")).toHaveText("已获取靶标 2 / 3");
  await expect(page.locator(".roof-flag.captured")).toHaveCount(2);
  await page.locator('[data-node="worker"]').focus();
  await page.keyboard.press("Enter");
  await expect(page.getByRole("heading", { name: "未访问节点" })).toBeVisible();
  await expect(page.locator("#details")).toContainText("靶标 C 未获取");
  await expect(page.locator("#compare")).toBeHidden();
});

test("defense telemetry builds the provenance column and keeps weak links uncertain", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.goto("/environment-preview.html");
  await page.getByRole("button", { name: "防御溯源", exact: true }).click();
  await expect(page.getByRole("heading", { name: "入站连接" })).toBeVisible();
  await expect(page.locator("#records li")).toHaveCount(1);
  await expect(page.locator(".proof-step:visible")).toHaveCount(1);
  await expect(page.locator("#proof-stats")).toHaveText("实体 1 · 关系 0");
  for (let i = 0; i < 3; i++)
    await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.locator("#panel-label")).toContainText("数据服务");
  await expect(page.locator("#claim")).toHaveText("待核实");
  await expect(page.locator("#details")).toContainText("待核实");
  await expect(page.locator(".route")).toHaveCount(3);
  await expect(page.locator(".route.inferred")).toHaveCount(2);
  await expect(page.locator(".flow")).toHaveCount(4);
  await expect(page.locator(".proof-step:visible")).toHaveCount(4);
  await expect(page.locator(".proof-link.inferred")).toHaveCount(2);
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.getByRole("heading", { name: "还原溯源图" })).toBeVisible();
  await expect(page.locator(".proof-summary")).toBeVisible();
  await expect(page.locator(".entity:visible")).toHaveCount(8);
  await expect(page.locator("#proof-stats")).toHaveText(
    "实体 8 · 关系 7 · 待核实 2",
  );
  await expect(page.locator("#compare-text")).toContainText("获取靶标 2 / 3");
  await page.locator('[data-node="entry"]').click();
  await expect(page.getByRole("heading", { name: "观测范围外" })).toBeVisible();
  await page.locator('[data-node="worker"]').focus();
  await page.keyboard.press("Enter");
  await expect(
    page.getByRole("heading", { name: "没有关联证据" }),
  ).toBeVisible();
  await page.getByRole("button", { name: /^靶标 A · 应用服务 A/ }).click();
  await expect(page.getByRole("heading", { name: "进程与文件" })).toBeVisible();
  await expect(page.locator(".entity:visible")).toHaveCount(4);
  await page.locator("#compare-switch").click();
  await expect(
    page.getByRole("button", { name: "攻击路径", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("#frame-title")).toHaveText("获取靶标 A");
  await expect(page.locator(".flow")).toHaveCount(0);
});

test("automatic tour advances, switches views, stops on selection and honors reduced motion", async ({
  page,
}) => {
  await page.clock.install();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await page.goto("/environment-preview.html");
  await expect(page.locator("#panel-label")).toContainText("接入终端");
  await page.clock.runFor(4600);
  await expect(page.locator("#panel-label")).toContainText("边界网关");
  await page.clock.runFor(4200 * 4);
  await expect(
    page.getByRole("button", { name: "防御溯源", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("#frame-title")).toHaveText("入站连接");
  await page.locator('[data-node="web"]').click();
  await expect(
    page.getByRole("button", { name: "开启自动演示" }),
  ).toBeVisible();
  await page.clock.runFor(9000);
  await expect(page.locator("#frame-title")).toHaveText("进程与文件");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.reload();
  await expect(
    page.getByRole("button", { name: "开启自动演示" }),
  ).toBeVisible();
});
