import { test, expect } from "@playwright/test";
import { readFile } from "node:fs/promises";
import { mock, assignments } from "./fixtures";

test("blue archive CLI downloads canonical tool and minimal scoped token, supports history and revoke", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "Blue",
        assignments: [{ ...assignments[0], seat_role: "blue", generation: 1 }],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/generations", (route) =>
    route.fulfill({
      json: {
        generations: [
          {
            generation: 0,
            started_at: "2026-10-01T00:00:00Z",
            ended_at: "2026-10-02T00:00:00Z",
            released: true,
          },
          {
            generation: 1,
            started_at: "2026-10-02T00:00:00Z",
            released: false,
          },
        ],
      },
    }),
  );
  await page.route("**/v1/assignments/a1/observations/stream**", (route) =>
    route.fulfill({
      json: {
        status: "success",
        data: { result: [] },
        pagination: { has_more: false },
      },
    }),
  );
  let issued = false,
    revoked = false;
  await page.route("**/v1/credentials**", async (route) => {
    if (route.request().method() === "POST") {
      expect(route.request().postDataJSON()).toEqual({
        name: "观测归档导出",
        assignment_id: "a1",
        scopes: ["observations:export"],
      });
      issued = true;
      await route.fulfill({ json: { token: "export-fixture-only" } });
    } else if (route.request().method() === "DELETE") {
      expect(new URL(route.request().url()).pathname).toBe(
        "/v1/credentials/export-id",
      );
      revoked = true;
      await route.fulfill({ status: 204 });
    } else
      await route.fulfill({
        json: {
          credentials:
            issued && !revoked
              ? [
                  {
                    id: "export-id",
                    name: "观测归档导出",
                    expires_at: "2099-01-01T00:00:00Z",
                  },
                ]
              : [],
        },
      });
  });
  await page.goto("/match/campaigns/l1/observations/a1");
  await page
    .getByText("命令行导出（大归档 / 断点续传）", { exact: true })
    .click();
  const command = page.getByLabel("归档导出完整命令");
  await expect(command).toContainText("--base-url 'http://127.0.0.1:4179'");
  await expect(command).toContainText("--assignment 'a1'");
  await expect(command).toContainText("--generation 1");
  await page.getByRole("button", { name: "G0 · 历史" }).click();
  await expect(command).toContainText("--generation 0");
  await expect(command).toContainText("archive-a1-G0");
  const toolPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "下载命令行导出工具" }).click();
  const tool = await toolPromise;
  expect(tool.suggestedFilename()).toBe("cyberfield-observation-export.py");
  expect(await readFile((await tool.path())!, "utf8")).toBe(
    await readFile("../../scripts/observation_export.py", "utf8"),
  );
  await page.getByRole("button", { name: "创建只读导出凭据" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByLabel("归档 API token")).toHaveAttribute(
    "type",
    "password",
  );
  const secretPromise = page.waitForEvent("download");
  await page.getByRole("button", { name: "下载凭据文件" }).click();
  const secret = await secretPromise;
  expect(secret.suggestedFilename()).toBe("cyberfield-export-a1.token");
  expect(await readFile((await secret.path())!, "utf8")).toBe(
    "export-fixture-only\n",
  );
  expect(await page.evaluate(() => JSON.stringify(localStorage))).not.toContain(
    "export-fixture-only",
  );
  expect(page.url()).not.toContain("export-fixture-only");
  await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "撤销 观测归档导出" }).click();
  await expect(
    page.getByRole("button", { name: "撤销 观测归档导出" }),
  ).toHaveCount(0);
  expect(revoked).toBe(true);
  await expect(page.getByRole("link", { name: /Grafana/ })).toHaveCount(0);
});
