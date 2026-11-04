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
    page.getByRole("heading", { name: "红队 agent", exact: true }),
  ).toBeVisible();
  await expect(page.locator(".agt-card")).toHaveCount(1);
  await page.getByRole("button", { name: "下一步", exact: true }).click();
  await page.locator('[data-agent-id="step-1"] > .agt-card').click();
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "2");
  await expect(page.locator(".env-route")).toHaveCount(1);
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "协作执行，完成场景目标",
  );
  await page.getByRole("button", { name: "下一步", exact: true }).click();
  await expect(page.locator(".env-route")).toHaveCount(2);
  await expect(page.locator(".env-roof-flag.is-captured")).toHaveCount(1);
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "协作执行，完成场景目标",
  );
  await page.getByRole("button", { name: "下一步" }).click();
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.getByRole("button", { name: "下一步" })).toBeDisabled();
  await expect(page.locator(".env-agent .env-col-stats")).toHaveText(
    "协作执行，完成场景目标",
  );
  await expect(
    page.locator('[data-agent-id="step-4"] > .agt-card'),
  ).toContainText("靶标 B");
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
  await page.getByRole("button", { name: "防御视角", exact: true }).click();
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
  await expect(
    page.locator(".env-proof .react-flow__node:visible"),
  ).toHaveCount(1);
  await expect(page.locator(".env-proof .env-col-stats")).toHaveText(
    "关联遥测，还原事件链",
  );
  for (let i = 0; i < 3; i++)
    await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "4");
  await expect(page.locator(".env-route")).toHaveCount(3);
  await expect(page.locator(".env-route.is-inferred")).toHaveCount(2);
  await expect(page.locator(".env-flow")).toHaveCount(4);
  await expect(
    page.locator(".env-proof .react-flow__node:visible"),
  ).toHaveCount(8);
  await expect(
    page.locator(
      '.env-proof .react-flow__edge path[style*="stroke-dasharray"]',
    ),
  ).toHaveCount(2);
  await page.getByRole("button", { name: "下一步" }).click();
  await expect(page.locator(".env-proof-summary")).toHaveCount(0);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "5");
  await expect(page.locator(".env-raw-scroll tbody tr")).toHaveCount(7);
  await page.locator('.env-topology [data-node="entry"]').click();
  await expect(page.getByRole("dialog")).toContainText("不在观测范围");
  await page.keyboard.press("Escape");
  await page.locator('.env-proof .react-flow__node[data-id="flagA"]').click();
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "5");
  await expect(
    page.locator(".env-proof .react-flow__node:visible"),
  ).toHaveCount(8);
  await expect(page.locator(".env-raw-scroll tbody tr")).toHaveCount(2);
  await page.getByRole("button", { name: "查看全部", exact: true }).click();
  await expect(page.locator(".env-raw-scroll tbody tr")).toHaveCount(7);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "5");
});

test("the tour plays automatically, pauses on a device note and honors reduced motion", async ({
  page,
}) => {
  await page.clock.install();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await openFigure(page);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
  await page.waitForTimeout(300);
  await page.clock.runFor(3400);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "2");
  await page.clock.runFor(3200 * 3);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "5");
  await page.clock.runFor(3200);
  await expect(
    page.getByRole("button", { name: "防御视角", exact: true }),
  ).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
  await page.locator('.env-topology [data-node="web"]').click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.clock.runFor(6000);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
  await page.keyboard.press("Escape");
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.reload();
  await page.locator(".env-figure").scrollIntoViewIfNeeded();
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
});

test("provenance nodes do not overlap and desktop columns share one height", async ({
  page,
}) => {
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  await page.getByRole("button", { name: "防御视角", exact: true }).click();
  for (let i = 0; i < 4; i++)
    await page.getByRole("button", { name: "下一步", exact: true }).click();
  for (const width of [390, 1024, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect
      .poll(async () =>
        page
          .locator(".env-proof .react-flow__node:visible")
          .evaluateAll((nodes) => {
            const boxes = nodes.map((n) => n.getBoundingClientRect());
            return (
              boxes.length === 8 &&
              boxes.every(
                (a, i) =>
                  a.height > 15 &&
                  boxes.every(
                    (b, j) =>
                      i === j ||
                      a.right <= b.left ||
                      b.right <= a.left ||
                      a.bottom <= b.top ||
                      b.bottom <= a.top,
                  ),
              )
            );
          }),
      )
      .toBe(true);
    const canvas = await page.locator(".env-blue-panels").boundingBox();
    const panel = await page.locator(".env-proof").boundingBox();
    expect(canvas!.y + canvas!.height).toBeLessThanOrEqual(
      panel!.y + panel!.height,
    );
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  }
});

test("actual AgentTree grows branches, measures connectors and folds children", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  const tree = page.locator(".agt");
  await expect(tree.locator(".agt-card")).toHaveCount(1);
  for (let i = 0; i < 4; i++)
    await page.getByRole("button", { name: "下一步", exact: true }).click();
  await expect(tree.locator(".agt-card")).toHaveCount(6);
  await expect(tree.locator(".agt-failed")).toHaveCount(1);
  await expect(
    tree.locator(".agt-depth-root > .agt-children > .agt-depth-first"),
  ).toHaveCount(3);
  await expect(tree.locator(".agt-depth-deep")).toHaveCount(2);
  await expect
    .poll(() =>
      tree
        .locator(".agt-links path")
        .evaluateAll(
          (paths) =>
            paths.length === 5 &&
            paths.every((p) => p.getAttribute("d")?.startsWith("M")),
        ),
    )
    .toBe(true);
  const cards = await tree
    .locator(".agt-depth-first > .agt-card")
    .evaluateAll((nodes) => nodes.map((n) => n.getBoundingClientRect().y));
  expect(Math.max(...cards) - Math.min(...cards)).toBeLessThan(2);
  await expect
    .poll(() =>
      tree
        .locator(".agt-avatar img")
        .evaluateAll(
          (imgs) =>
            imgs.length === 6 &&
            imgs.every(
              (i) =>
                i instanceof HTMLImageElement &&
                i.complete &&
                i.naturalWidth > 0,
            ),
        ),
    )
    .toBe(true);
  await tree
    .getByRole("button", { name: "Fold the sub-agents of 执行者", exact: true })
    .click();
  await expect(tree.locator(".agt-card")).toHaveCount(4);
  await tree
    .getByRole("button", { name: /Show .* sub-agents of 执行者/ })
    .click();
  await expect(tree.locator(".agt-card")).toHaveCount(6);
  await page.setViewportSize({ width: 390, height: 900 });
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth <= innerWidth),
    )
    .toBe(true);
});

test("duration is visible without fake cost and descendant wires clear the cards", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  for (let i = 0; i < 4; i++)
    await page.getByRole("button", { name: "下一步", exact: true }).click();
  await expect(page.locator(".agt-card-bottom .agt-time")).toHaveCount(6);
  await expect(page.locator(".agt-time").first()).toHaveText("12s");
  await expect
    .poll(() =>
      page.locator(".agt").evaluate((tree) => {
        const parent = tree.querySelector(
          '[data-agent-id="step-3"] > .agt-card',
        );
        const child = tree.querySelector(
          '[data-agent-id="failed"] > .agt-card',
        );
        return parent && child
          ? child.getBoundingClientRect().left -
              parent.getBoundingClientRect().left
          : 0;
      }),
    )
    .toBeGreaterThanOrEqual(28);
  await page.getByRole("button", { name: "防御视角", exact: true }).click();
  await expect(page.locator(".showcase-provenance")).toBeVisible();
  const graph = await page.locator(".env-showcase-graph").boundingBox();
  const logs = await page.locator(".env-raw-panel").boundingBox();
  expect(logs!.x).toBeGreaterThanOrEqual(graph!.x + graph!.width - 1);
});

test("telemetry uses node column and horizontal scrolling, initial zoom is capped", async ({
  page,
}) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  await page.getByRole("button", { name: "防御视角", exact: true }).click();
  await expect(
    page.getByRole("columnheader", { name: "节点", exact: true }),
  ).toBeVisible();
  await expect
    .poll(() =>
      page
        .locator(".showcase-provenance .react-flow__viewport")
        .evaluate((e) => new DOMMatrix(getComputedStyle(e).transform).a),
    )
    .toBeLessThanOrEqual(0.85);
  for (let i = 0; i < 3; i++)
    await page.getByRole("button", { name: "下一步", exact: true }).click();
  await expect(page.locator(".showcase-edge-flow")).toHaveCount(2);
  const scroll = page.getByRole("region", { name: "可横向滚动的事件表" });
  expect(await scroll.evaluate((e) => e.scrollWidth > e.clientWidth)).toBe(
    true,
  );
  expect(
    await scroll
      .locator("tbody td")
      .evaluateAll((cells) =>
        cells.every((c) => getComputedStyle(c).whiteSpace === "nowrap"),
      ),
  ).toBe(true);
  await scroll.evaluate((e) => {
    e.scrollLeft = e.scrollWidth;
  });
  expect(await scroll.evaluate((e) => e.scrollLeft)).toBeGreaterThan(0);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth,
    ),
  ).toBe(true);
});

test("simulated time and tokens grow while running and freeze on pause", async ({
  page,
}) => {
  await page.clock.install();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await openFigure(page);
  await page.clock.runFor(2100);
  await expect(page.locator('[data-agent-id="root"] .agt-time')).toHaveText(
    "2s",
  );
  await expect(
    page.locator('[data-agent-id="root"] .agt-tokens'),
  ).toHaveAttribute("data-tokens", "74");
  await page.locator('.env-topology [data-node="entry"]').click();
  await page.clock.runFor(5000);
  await expect(page.locator('[data-agent-id="root"] .agt-time')).toHaveText(
    "2s",
  );
  await expect(
    page.locator('[data-agent-id="root"] .agt-tokens'),
  ).toHaveAttribute("data-tokens", "74");
});

test("scene legends stay inside the scene on each side", async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1000 });
  await page.emulateMedia({ reducedMotion: "reduce" });
  await openFigure(page);
  for (const view of ["attack", "defense"]) {
    if (view === "defense")
      await page.getByRole("button", { name: "防御视角", exact: true }).click();
    const scene = page.locator(".env-range");
    const legend = scene.locator(".env-legend");
    await expect(legend).toBeVisible();
    const s = await scene.boundingBox(),
      l = await legend.boundingBox(),
      map = await scene.locator(".env-map").boundingBox();
    expect(l!.x).toBeGreaterThanOrEqual(s!.x);
    expect(l!.x + l!.width).toBeLessThanOrEqual(s!.x + s!.width + 1);
    expect(l!.y).toBeGreaterThanOrEqual(map!.y + map!.height);
    expect(l!.y + l!.height).toBeLessThanOrEqual(s!.y + s!.height + 1);
    await expect(legend).toContainText(
      view === "attack" ? "行动路径" : "遥测汇聚",
    );
  }
});

test("pause control freezes tour and metrics and resumes explicitly", async ({
  page,
}) => {
  await page.clock.install();
  await page.emulateMedia({ reducedMotion: "no-preference" });
  await openFigure(page);
  await page.clock.runFor(1100);
  await page.getByRole("button", { name: "暂停演示", exact: true }).click();
  const before = await page.locator(".agt-time").first().textContent();
  await page.clock.runFor(7000);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "1");
  await expect(page.locator(".agt-time").first()).toHaveText(before!);
  await page.getByRole("button", { name: "继续演示", exact: true }).click();
  await page.clock.runFor(3400);
  await expect(page.locator(".env-nav")).toHaveAttribute("data-step", "2");
});
