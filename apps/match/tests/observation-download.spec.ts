import { test, expect, type Page } from "@playwright/test";
import { mock, assignments } from "./fixtures";

async function setup(page: Page, mode = "normal") {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "Blue",
        assignments: [{ ...assignments[0], seat_role: "blue" }],
      },
    }),
  );
  await page.route("**/observations/generations", (r) =>
    r.fulfill({
      json: {
        generations: [
          {
            generation: 0,
            started_at: "2026-10-01T00:00:00Z",
            released: false,
          },
        ],
      },
    }),
  );
  await page.route("**/observations/stream**", (r) =>
    r.fulfill({
      json: {
        status: "success",
        data: { result: [] },
        pagination: { has_more: false },
      },
    }),
  );
  await page.addInitScript((mode) => {
    const state = { writes: 0, bytes: 0, closed: false, aborted: false };
    Object.assign(window, { exportTest: state });
    Object.defineProperty(window, "showSaveFilePicker", {
      configurable: true,
      value: async () => {
        if (mode === "cancel")
          throw new DOMException("cancelled", "AbortError");
        return {
          createWritable: async () => ({
            write: async (data: Uint8Array) => {
              state.writes++;
              state.bytes += data.byteLength;
            },
            close: async () => {
              state.closed = true;
            },
            abort: async () => {
              state.aborted = true;
            },
          }),
        };
      },
    });
  }, mode);
}
const frame = (
  n: number,
  complete: boolean,
  snapshot = "fixed",
  payload = "x",
) =>
  JSON.stringify({
    type: "event",
    sequence: 1,
    offset: n,
    event: { payload },
  }) +
  "\n" +
  JSON.stringify({
    type: "checkpoint",
    count: 1,
    complete,
    snapshot: { prefix_digest: snapshot },
    ...(!complete ? { next_cursor: "cursor-" + (n + 1) } : {}),
  }) +
  "\n";

test("disk export exceeds 64 MiB and 100 chunks without buffering the full archive", async ({
  page,
}) => {
  test.setTimeout(120000);
  await setup(page);
  let requests = 0,
    bytes = 0;
  await page.route("**/observations/export**", (r) => {
    const n = requests++;
    const q = new URL(r.request().url()).searchParams;
    expect(q.get("generation")).toBe("0");
    expect(q.get("cursor")).toBe(n ? "cursor-" + n : null);
    const body = frame(n, n === 109, "fixed", "观".repeat(220000));
    bytes += Buffer.byteLength(body);
    return r.fulfill({ contentType: "application/x-ndjson", body });
  });
  await page.goto("/match/campaigns/l1/observations/a1");
  await page.getByRole("button", { name: "导出 G0", exact: true }).click();
  await expect(
    page.getByRole("status").filter({ hasText: "导出完成" }),
  ).toBeVisible({ timeout: 90000 });
  const state = await page.evaluate(() => Reflect.get(window, "exportTest"));
  expect(state).toEqual({ writes: 110, bytes, closed: true, aborted: false });
  expect(bytes).toBeGreaterThan(64 * 1024 * 1024);
  expect(requests).toBe(110);
});

for (const failure of [
  "truncated",
  "changed-snapshot",
  "repeated-cursor",
  "bad-count",
  "denied",
]) {
  test(`disk export aborts instead of saving an incomplete archive: ${failure}`, async ({
    page,
  }) => {
    await setup(page);
    let requests = 0;
    await page.route("**/observations/export**", (r) => {
      const n = requests++;
      if (!n)
        return r.fulfill({
          contentType: "application/x-ndjson",
          body: frame(0, false),
        });
      if (failure === "denied")
        return r.fulfill({
          status: 403,
          json: { error: "observation access revoked" },
        });
      let body = frame(
        1,
        true,
        failure === "changed-snapshot" ? "changed" : "fixed",
      );
      if (failure === "truncated") body = body.slice(0, -1);
      if (failure === "bad-count")
        body = body.replace('"count":1', '"count":2');
      if (failure === "repeated-cursor")
        body = frame(1, false).replace("cursor-2", "cursor-1");
      return r.fulfill({ contentType: "application/x-ndjson", body });
    });
    await page.goto("/match/campaigns/l1/observations/a1");
    await page.getByRole("button", { name: "导出 G0", exact: true }).click();
    await expect(page.getByRole("alert")).toBeVisible();
    const state = await page.evaluate(() => Reflect.get(window, "exportTest"));
    expect(state.writes).toBe(1);
    expect(state.closed).toBe(false);
    expect(state.aborted).toBe(true);
  });
}

test("cancelling the file picker does not request an archive or show success", async ({
  page,
}) => {
  await setup(page, "cancel");
  let requests = 0;
  await page.route("**/observations/export**", (r) => {
    requests++;
    return r.abort();
  });
  await page.goto("/match/campaigns/l1/observations/a1");
  await page.getByRole("button", { name: "导出 G0", exact: true }).click();
  await expect(
    page.getByRole("button", { name: "导出 G0", exact: true }),
  ).toBeEnabled();
  expect(requests).toBe(0);
  await expect(page.getByRole("alert")).toHaveCount(0);
});
