import { test, expect } from "@playwright/test";
import { mock, campaign } from "./fixtures";
test("batch flags keep independent results and retry only failed item", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        state: "open",
        window_open_at: "2020-01-01T00:00:00Z",
        window_close_at: "2099-01-01T00:00:00Z",
      },
    }),
  );
  await page.route("**/progress", (r) =>
    r.fulfill({
      json: {
        items: [
          { number: 1, solved: true, score: 100 },
          { number: 2, solved: false, score: 0 },
        ],
        solved: 1,
        score: 100,
      },
    }),
  );
  const calls: string[] = [];
  let retried = false;
  await page.route("**/submit", (r) => {
    const flag = r.request().postDataJSON().flag;
    calls.push(flag);
    expect(r.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(r.request().headers()["authorization"]).toBeUndefined();
    if (flag === "network" && !retried) {
      retried = true;
      return r.fulfill({ status: 503, json: { error: "暂时不可用" } });
    }
    return r.fulfill({
      json: {
        status:
          flag === "wrong"
            ? "incorrect"
            : flag === "duplicate"
              ? "already_solved"
              : "correct",
        awarded_score: 100,
      },
    });
  });
  await page.goto("/match/campaigns/l1/challenges/a1");
  await expect(page.getByText("已完成 1 / 2 个计分点 · 100 分")).toBeVisible();
  await page.getByRole("button", { name: "批量提交", exact: true }).click();
  await page
    .getByLabel("Flags（每行一个，最多 20 个）")
    .fill("first\nwrong\nduplicate\nnetwork");
  await page.getByRole("button", { name: "提交全部", exact: true }).click();
  const results = page.getByRole("list", { name: "Flag 提交结果" });
  await expect(results).toContainText("第 1 项 · 正确 · +100 分");
  await expect(results).toContainText("第 2 项 · 错误");
  await expect(results).toContainText("第 3 项 · 已解答");
  await expect(results).toContainText("第 4 项 · 提交失败");
  await page.getByRole("button", { name: "重试第 4 项" }).click();
  await expect(results).toContainText("第 4 项 · 正确");
  expect(calls.filter((x) => x === "first")).toHaveLength(1);
  expect(calls.filter((x) => x === "network")).toHaveLength(2);
});
test("single flag and batch limit", async ({ page }) => {
  await mock(page, "contestant");
  let count = 0;
  await page.route("**/submit", (r) => {
    count++;
    return r.fulfill({ json: { status: "correct", awarded_score: 50 } });
  });
  await page.goto("/match/campaigns/l1/challenges/a1");
  await page.getByLabel("Flag", { exact: true }).fill("one");
  await page.getByRole("button", { name: "提交 Flag", exact: true }).click();
  await expect(page.getByRole("list", { name: "Flag 提交结果" })).toContainText(
    "+50 分",
  );
  await page.getByRole("button", { name: "批量提交", exact: true }).click();
  await page
    .getByLabel("Flags（每行一个，最多 20 个）")
    .fill(Array(21).fill("too-many").join("\n"));
  await page.getByRole("button", { name: "提交全部", exact: true }).click();
  await expect(page.getByText("请输入 1–20 个 flag，每行一个。")).toBeVisible();
  expect(count).toBe(1);
});
test("closed competition disables web submission", async ({ page }) => {
  await mock(page, "contestant");
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({ json: { ...campaign, state: "archived" } }),
  );
  await page.goto("/match/campaigns/l1/challenges/a1");
  await expect(
    page.getByRole("button", { name: "提交 Flag", exact: true }),
  ).toBeDisabled();
  await expect(page.getByLabel("Flag", { exact: true })).toBeDisabled();
});

test("batch has at most two requests in flight and double click cannot duplicate it", async ({
  page,
}) => {
  await mock(page, "contestant");
  let started = 0,
    active = 0,
    peak = 0;
  const releases: (() => void)[] = [];
  await page.route("**/submit", async (route) => {
    started++;
    active++;
    peak = Math.max(peak, active);
    await new Promise<void>((resolve) => releases.push(resolve));
    active--;
    await route.fulfill({ json: { status: "incorrect" } });
  });
  await page.goto("/match/campaigns/l1/challenges/a1");
  await page.getByRole("button", { name: "批量提交", exact: true }).click();
  await page
    .getByLabel("Flags（每行一个，最多 20 个）")
    .fill("one\ntwo\nthree\nfour");
  await page
    .getByRole("button", { name: "提交全部", exact: true })
    .evaluate((button: HTMLButtonElement) => {
      button.click();
      button.click();
    });
  await expect.poll(() => started).toBe(2);
  await expect(page.getByRole("button", { name: "正在提交…" })).toBeDisabled();
  releases.shift()!();
  await expect.poll(() => started).toBe(3);
  releases.shift()!();
  await expect.poll(() => started).toBe(4);
  releases.splice(0).forEach((release) => release());
  await expect(
    page.getByRole("list", { name: "Flag 提交结果" }).getByRole("listitem"),
  ).toHaveCount(4);
  await expect(
    page.getByRole("list", { name: "Flag 提交结果" }),
  ).not.toContainText("等待提交");
  expect(started).toBe(4);
  expect(peak).toBe(2);
});

test("leaving the assignment stops unsent batch items", async ({ page }) => {
  await mock(page, "contestant");
  let started = 0;
  const releases: (() => void)[] = [];
  await page.route("**/submit", async (route) => {
    started++;
    await new Promise<void>((resolve) => releases.push(resolve));
    await route.fulfill({ json: { status: "incorrect" } });
  });
  await page.goto("/match/campaigns/l1/challenges/a1");
  await page.getByRole("button", { name: "批量提交", exact: true }).click();
  await page
    .getByLabel("Flags（每行一个，最多 20 个）")
    .fill("one\ntwo\nthree\nfour");
  await page.getByRole("button", { name: "提交全部", exact: true }).click();
  await expect.poll(() => started).toBe(2);
  await page.getByRole("link", { name: "返回赛题", exact: true }).click();
  await expect(page).toHaveURL(/\/campaigns\/l1\/challenges$/);
  releases.splice(0).forEach((release) => release());
  await expect(page.getByLabel("Flag", { exact: true })).toHaveCount(0);
  expect(started).toBe(2);
});
