import { test, expect, type Page } from "@playwright/test";

async function openFigure(page: Page) {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, user: null } }),
  );
  await page.route("**/v1/contestant/campaigns", (route) =>
    route.fulfill({ json: { campaigns: [] } }),
  );
  await page.goto("/");
  const figure = page.locator(".env-figure");
  await figure.scrollIntoViewIfNeeded();
  await expect(figure).toBeVisible();
  return figure;
}

test("attack chain advances the path and captures objectives without a playback slider", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  await expect(page.getByRole("slider")).toHaveCount(0);
  await expect(
    page.getByRole("heading", { name: "Agent 轨迹", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".env-tree-step")).toHaveCount(5);
  await page
    .getByRole("button", { name: "步骤 02：边界网关，定位入口", exact: true })
    .click();
  await expect(page.locator(".env-step")).toHaveText("步骤 02 / 05");
  await expect(page.locator(".env-route")).toHaveCount(1);
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "已获取靶标 0 / 3",
  );
  await page.keyboard.press("ArrowRight");
  await expect(page.getByRole("button", { name: /^步骤 03/ })).toBeFocused();
  await expect(page.locator(".env-route")).toHaveCount(2);
  await expect(page.locator(".env-roof-flag.is-captured")).toHaveCount(1);
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "已获取靶标 1 / 3",
  );
  await page.getByRole("button", { name: "下一步" }).click();
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.getByRole("button", { name: "下一步" })).toBeDisabled();
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "已获取靶标 2 / 3",
  );
  await expect(page.locator(".env-tree-step.is-running")).toContainText(
    "获取靶标 B",
  );
  await expect(page.locator(".env-roof-flag.is-captured")).toHaveCount(2);
  await page.locator('.env-topology [data-node="worker"]').click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("不在本次演练路径中");
  await expect(dialog).toContainText("靶标 C 未获取");
  await page.keyboard.press("Escape");
  await expect(dialog).toBeHidden();
});

test("defense telemetry builds the provenance tree and keeps weak links uncertain", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  await page.getByRole("button", { name: "防御溯源", exact: true }).click();
  await expect(page.locator(".env-step")).toHaveText("步骤 01 / 05 · 00:12");
  await expect(page.locator(".env-pill:visible")).toHaveCount(1);
  await expect(page.locator(".env-proof .env-col-stats")).toHaveText(
    "实体 1 · 关系 0",
  );
  for (let i = 0; i < 3; i++)
    await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.locator(".env-step")).toHaveText("步骤 04 / 05 · 00:58");
  await expect(page.locator(".env-route")).toHaveCount(3);
  await expect(page.locator(".env-route.is-inferred")).toHaveCount(2);
  await expect(page.locator(".env-flow")).toHaveCount(4);
  await expect(page.locator(".env-pill:visible")).toHaveCount(8);
  await expect(page.locator(".env-edge.is-inferred")).toHaveCount(2);
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.locator(".env-proof-summary")).toBeVisible();
  await expect(page.locator(".env-step")).toHaveText("步骤 05 / 05 · 汇总");
  await expect(page.locator(".env-proof .env-col-stats")).toHaveText(
    "实体 8 · 关系 7 · 待核实 2",
  );
  await page.locator('.env-topology [data-node="entry"]').click();
  await expect(page.getByRole("dialog")).toContainText("不在观测范围");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: /^靶标 A · 应用服务 A/ }).click();
  await expect(page.locator(".env-step")).toHaveText("步骤 02 / 05 · 00:26");
  await expect(page.locator(".env-proof .env-col-stats")).toHaveText(
    "实体 4 · 关系 3 · 待核实 1",
  );
});

test("the tour plays automatically, pauses on a device note and honors reduced motion", async ({
  page,
}) => {
  await page.clock.install();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await openFigure(page);
  await expect(page.locator(".env-step")).toHaveText("步骤 01 / 05");
  await page.waitForTimeout(300);
  await page.clock.runFor(3400);
  await expect(page.locator(".env-step")).toHaveText("步骤 02 / 05");
  await page.clock.runFor(3200 * 3);
  await expect(page.locator(".env-step")).toHaveText("步骤 05 / 05");
  await page.clock.runFor(3200);
  await expect(
    page.getByRole("button", { name: "防御溯源", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".env-step")).toHaveText("步骤 01 / 05 · 00:12");
  await page.locator('.env-topology [data-node="web"]').click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.clock.runFor(6000);
  await expect(page.locator(".env-step")).toHaveText("步骤 01 / 05 · 00:12");
  await page.keyboard.press("Escape");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.reload();
  await page.locator(".env-figure").scrollIntoViewIfNeeded();
  await expect(page.locator(".env-step")).toHaveText("步骤 01 / 05");
});
