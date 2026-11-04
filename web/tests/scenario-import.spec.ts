import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { expect, test, type Page, type TestInfo } from "@playwright/test";
import { assignments, campaign, mock } from "./fixtures";

const metadata =
  "name: 网站导入赛题\ndifficulty: L1\ndescription: 用于验证网页端赛题导入。\ntask_low: 获取目标服务中的 flag。\n";

async function makeBundle(testInfo: TestInfo, valid = true) {
  const directory = testInfo.outputPath(
    valid ? "scenario-bundle" : "invalid-scenario",
  );
  await mkdir(directory, { recursive: true });
  await writeFile(path.join(directory, "metadata.yaml"), metadata);
  if (valid) {
    await mkdir(path.join(directory, "sysbox"));
    await writeFile(
      path.join(directory, "sysbox/main.hcl"),
      'resource "sysbox_node" "web" {}\n',
    );
  }
  return directory;
}

async function chooseBundle(page: Page, directory: string) {
  await page.getByLabel("赛题 bundle 文件夹").setInputFiles(directory);
}

test("late scenario detail cannot replace a newer preview", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/scenarios", (route) =>
    route.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-1", name: "第一题" },
          { revision_id: "rev-2", name: "第二题" },
        ],
      },
    }),
  );
  let releaseFirst!: () => void;
  const first = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });
  let firstFinished = false;
  await page.route("**/v1/scenarios/rev-*", async (route) => {
    const id = route.request().url().split("/").pop();
    if (id === "rev-1") await first;
    await route.fulfill({
      json: { revision_id: id, name: id === "rev-1" ? "第一题" : "第二题" },
    });
    if (id === "rev-1") firstFinished = true;
  });

  await page.goto("/admin/campaigns/new");
  await page.getByRole("button", { name: "查看题面" }).first().click();
  await page.getByRole("button", { name: "查看题面" }).nth(1).click();
  await expect(page.getByRole("dialog", { name: "第二题" })).toBeVisible();
  releaseFirst();
  await expect.poll(() => firstFinished).toBe(true);
  await expect(page.getByRole("dialog", { name: "第二题" })).toBeVisible();
});

test("admin imports a scenario bundle in the platform catalog", async ({
  page,
}, testInfo) => {
  await mock(page);
  let imported = false;
  let requestBody: { files: Record<string, string> } | undefined;

  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST") {
      requestBody = route.request().postDataJSON();
      expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
      imported = true;
      return route.fulfill({
        status: 201,
        json: {
          revision_id: "sha256:1234567890abcdef",
          digest: "sha256:1234567890abcdef",
        },
      });
    }
    return route.fulfill({
      json: {
        scenarios: imported
          ? [
              {
                revision_id: "sha256:1234567890abcdef",
                name: "网站导入赛题",
                difficulty: "L1",
              },
            ]
          : [],
      },
    });
  });

  await page.goto("/admin/scenarios");
  await expect(page.getByText("暂无已发布赛题。")).toBeVisible();
  await expect(page.getByText("先用脚本发布 scenario。")).toHaveCount(0);

  await page.getByRole("button", { name: "导入赛题" }).click();
  await expect(page.getByText("未选择文件夹", { exact: true })).toBeVisible();
  await expect(page.getByText("选择文件夹", { exact: true })).toBeVisible();
  await chooseBundle(page, await makeBundle(testInfo));
  await expect(page.getByText("scenario-bundle", { exact: true })).toHaveCount(
    2,
  );
  await expect(page.getByText("metadata.yaml", { exact: true })).toBeVisible();
  await expect(
    page.getByText("sysbox/main.hcl", { exact: true }),
  ).toBeVisible();
  await page.getByRole("button", { name: "确认导入" }).click();

  await expect(page.getByText("赛题导入成功", { exact: true })).toBeVisible();
  expect(Object.keys(requestBody?.files ?? {}).sort()).toEqual([
    "metadata.yaml",
    "sysbox/main.hcl",
  ]);
  expect(requestBody?.files["metadata.yaml"]).toBe(
    Buffer.from(metadata).toString("base64"),
  );

  await page.getByRole("button", { name: "完成" }).click();
  await expect(page.getByText("网站导入赛题", { exact: true })).toBeVisible();
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  await expect(page.getByRole("button", { name: "移除赛题" })).toBeDisabled();
});

test("invalid bundle is rejected before publishing", async ({
  page,
}, testInfo) => {
  await mock(page);
  let publishRequests = 0;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST") publishRequests++;
    await route.fulfill({ json: { scenarios: [] } });
  });

  await page.goto("/admin/scenarios");
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, await makeBundle(testInfo, false));

  await expect(
    page.getByText("赛题 bundle 必须包含非空的 sysbox/ 子目录"),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "确认导入" })).toBeDisabled();
  expect(publishRequests).toBe(0);
});

test("publish failure keeps the selected bundle available for retry", async ({
  page,
}, testInfo) => {
  await mock(page);
  let publishRequests = 0;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "GET") {
      return route.fulfill({ json: { scenarios: [] } });
    }
    publishRequests++;
    return route.fulfill({
      status: 500,
      json: { error: "服务暂不可用" },
    });
  });

  await page.goto("/admin/scenarios");
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, await makeBundle(testInfo));
  await page.getByRole("button", { name: "确认导入" }).click();

  await expect(page.getByText("服务暂不可用", { exact: true })).toBeVisible();
  await expect(
    page.getByText("sysbox/main.hcl", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("button", { name: "确认导入" })).toBeEnabled();
  expect(publishRequests).toBe(1);
});

test("admin atomically removes all checked scenario revisions", async ({
  page,
}) => {
  await mock(page);
  const scenarios = [
    { revision_id: "rev-1", name: "边界门户", difficulty: "L1" },
    { revision_id: "rev-2", name: "订单服务", difficulty: "L2" },
  ];
  let removed = false;
  let requestBody: { revision_ids: string[] } | undefined;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "DELETE") {
      requestBody = route.request().postDataJSON();
      expect(route.request().headers()["x-csrf-token"]).toBe("csrf-fixture");
      removed = true;
      return route.fulfill({ json: { removed: ["rev-1", "rev-2"] } });
    }
    return route.fulfill({ json: { scenarios: removed ? [] : scenarios } });
  });

  await page.goto("/admin/scenarios");
  const importButton = page.getByRole("button", { name: "导入赛题" });
  const removeButton = page.getByRole("button", { name: "移除赛题" });
  await expect(removeButton).toBeDisabled();
  await expect(removeButton).toHaveClass(/text-destructive/);
  const toolbarButtons = importButton.locator("xpath=..").getByRole("button");
  await expect(toolbarButtons.nth(0)).toHaveAccessibleName("导入赛题");
  await expect(toolbarButtons.nth(1)).toHaveAccessibleName("移除赛题");

  for (const checkbox of await page.getByRole("checkbox").all()) {
    await checkbox.check();
  }
  await removeButton.click();
  await expect(
    page.getByRole("heading", { name: "移除 2 个赛题？" }),
  ).toBeVisible();
  await expect(page.getByText("边界门户", { exact: true })).toHaveCount(2);
  await expect(page.getByText("订单服务", { exact: true })).toHaveCount(2);
  await page.getByRole("button", { name: "确认移除" }).click();

  await expect(
    page.getByRole("heading", { name: "移除 2 个赛题？" }),
  ).toHaveCount(0);
  expect(requestBody).toEqual({ revision_ids: ["rev-1", "rev-2"] });
  await expect(page.getByRole("checkbox")).toHaveCount(0);
  await expect(page.getByText("暂无已发布赛题。")).toBeVisible();
});

test("archived campaign details stay readable after global scenario deletion", async ({
  page,
}) => {
  await mock(page);
  let removed = false;
  await page.route("**/v1/scenarios", (route) => {
    if (route.request().method() === "DELETE") {
      removed = true;
      return route.fulfill({ json: { removed: ["rev-1"] } });
    }
    return route.fulfill({
      json: {
        scenarios: removed ? [] : [{ revision_id: "rev-1", name: "边界门户" }],
      },
    });
  });
  await page.route("**/v1/scenarios/rev-1", (route) =>
    route.fulfill({ status: 404, json: { error: "Deleted scenario" } }),
  );
  await page.route("**/v1/campaigns/l1", (route) =>
    route.fulfill({ json: { ...campaign, state: "archived" } }),
  );
  await page.route("**/v1/assignments/a1", (route) =>
    route.fulfill({
      json: {
        ...assignments[0],
        campaign_id: "l1",
        active: false,
        phase: "gone",
        outcome: "abandoned",
        events: [
          {
            occurred_at: "2026-10-29T00:00:00Z",
            actor: "controller",
            from_phase: "ready",
            to_phase: "gone",
            reason: "campaign_archived",
            message: "Historical archive event",
          },
        ],
      },
    }),
  );
  await page.goto("/admin/scenarios");
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "移除赛题", exact: true }).click();
  await page.getByRole("button", { name: "确认移除", exact: true }).click();
  await expect(
    page.getByText("暂无已发布赛题。", { exact: true }),
  ).toBeVisible();
  await page.goto("/admin/campaigns/l1/challenges");
  await expect(
    page.getByRole("row").filter({ hasText: "边界门户" }),
  ).toContainText("rev-1");
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(
    page.getByRole("heading", { name: "环境详情", exact: true }),
  ).toBeVisible();
  await expect(page.getByText("边界门户", { exact: true })).toBeVisible();
  await expect(
    page.getByText("Historical archive event", { exact: true }),
  ).toBeVisible();
});

test("removal conflict preserves the checked scenarios", async ({ page }) => {
  await mock(page);
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "DELETE") {
      return route.fulfill({
        status: 409,
        json: { error: "赛题已被比赛引用，无法删除" },
      });
    }
    return route.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-1", name: "边界门户", difficulty: "L1" },
        ],
      },
    });
  });

  await page.goto("/admin/scenarios");
  await page.getByRole("checkbox").check();
  await page.getByRole("button", { name: "移除赛题" }).click();
  await page.getByRole("button", { name: "确认移除" }).click();

  await expect(page.getByText("赛题已被比赛引用，无法删除")).toBeVisible();
  await page.getByRole("button", { name: "取消" }).click();
  await expect(page.getByRole("checkbox")).toBeChecked();
  await expect(page.getByText("边界门户", { exact: true })).toHaveCount(1);
});

test("late initial list cannot overwrite a newly imported revision", async ({
  page,
}, testInfo) => {
  await mock(page);
  let releaseInitial!: () => void;
  const initialGate = new Promise<void>((resolve) => {
    releaseInitial = resolve;
  });
  let requestedInitial!: () => void;
  const initialRequested = new Promise<void>((resolve) => {
    requestedInitial = resolve;
  });
  let first = true;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST")
      return route.fulfill({
        status: 201,
        json: { revision_id: "rev-new", digest: "rev-new" },
      });
    if (first) {
      first = false;
      requestedInitial();
      await initialGate;
      return route.fulfill({
        json: {
          scenarios: [
            { revision_id: "rev-old", name: "过期列表", difficulty: "L1" },
          ],
        },
      });
    }
    return route.fulfill({
      json: {
        scenarios: [
          { revision_id: "rev-new", name: "新发布题目", difficulty: "L1" },
        ],
      },
    });
  });
  await page.goto("/admin/scenarios");
  await initialRequested;
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, await makeBundle(testInfo));
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(page.getByText("赛题导入成功", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "完成" }).click();
  await expect(page.getByText("新发布题目", { exact: true })).toBeVisible();
  const response = page.waitForResponse(
    (r) => r.url().endsWith("/v1/scenarios") && r.request().method() === "GET",
  );
  releaseInitial();
  await response;
  // Wait for browser fetch callbacks and React's render after the stale response.
  await page.evaluate(
    () =>
      new Promise((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(resolve)),
      ),
  );
  await expect(page.getByText("新发布题目", { exact: true })).toBeVisible();
  await expect(page.getByText("过期列表", { exact: true })).toHaveCount(0);
  await expect(page.getByRole("checkbox")).not.toBeChecked();
});

test("refresh failure retries the list without republishing", async ({
  page,
}, testInfo) => {
  await mock(page);
  let published = 0,
    reads = 0;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST") {
      published++;
      return route.fulfill({
        status: 201,
        json: { revision_id: "rev-new", digest: "rev-new" },
      });
    }
    reads++;
    if (reads === 2)
      return route.fulfill({
        status: 503,
        json: { error: "服务暂不可用" },
      });
    return route.fulfill({
      json: {
        scenarios: published
          ? [{ revision_id: "rev-new", name: "新发布题目", difficulty: "L1" }]
          : [],
      },
    });
  });
  await page.goto("/admin/scenarios");
  await expect(page.getByText("暂无已发布赛题。")).toBeVisible();
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, await makeBundle(testInfo));
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(page.getByRole("button", { name: "重试刷新" })).toBeVisible();
  await expect(
    page.getByText("已发布，赛题列表已刷新。", { exact: false }),
  ).toHaveCount(0);
  await page.getByRole("button", { name: "重试刷新" }).click();
  await page.getByRole("button", { name: "完成" }).click();
  await expect(page.getByText("新发布题目", { exact: true })).toBeVisible();
  await expect(page.getByRole("checkbox")).not.toBeChecked();
  expect(published).toBe(1);
});

for (const topology of [
  { path: "sysbox/files/setup.sh", content: "echo hi", onSelect: true },
  { path: "sysbox/modules/main.hcl", content: "topology {}", onSelect: true },
  { path: "sysbox/main.hcl", content: "", onSelect: true },
  { path: "sysbox/main.hcl", content: " \n\t", onSelect: false },
]) {
  test(`rejects invalid topology ${topology.path} (${JSON.stringify(topology.content)})`, async ({
    page,
  }, testInfo) => {
    await mock(page);
    let publishRequests = 0;
    await page.route("**/v1/scenarios", async (route) => {
      if (route.request().method() === "POST") publishRequests++;
      await route.fulfill({ json: { scenarios: [] } });
    });
    const directory = testInfo.outputPath("bad-topology");
    await mkdir(path.dirname(path.join(directory, topology.path)), {
      recursive: true,
    });
    await writeFile(path.join(directory, topology.path), topology.content);
    await writeFile(path.join(directory, "metadata.yaml"), metadata);
    await page.goto("/admin/scenarios");
    await page.getByRole("button", { name: "导入赛题" }).click();
    await chooseBundle(page, directory);
    if (!topology.onSelect)
      await page.getByRole("button", { name: "确认导入" }).click();
    await expect(
      page.getByText("请在 sysbox/ 目录根部提供至少一个非空的 .hcl 拓扑文件", {
        exact: true,
      }),
    ).toBeVisible();
    if (topology.onSelect)
      await expect(
        page.getByRole("button", { name: "确认导入" }),
      ).toBeDisabled();
    expect(publishRequests).toBe(0);
  });
}

test("metadata field errors identify the field and allow selecting a corrected bundle", async ({
  page,
}, testInfo) => {
  await mock(page);
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST")
      return route.fulfill({
        status: 400,
        json: { error: "metadata.yaml 的 name 字段必须是文本" },
      });
    return route.fulfill({ json: { scenarios: [] } });
  });
  const directory = await makeBundle(testInfo);
  await writeFile(path.join(directory, "metadata.yaml"), "name: 123\n");
  await page.goto("/admin/scenarios");
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, directory);
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(
    page.getByText("metadata.yaml 的 name 字段必须是文本", { exact: true }),
  ).toBeVisible();
  await writeFile(path.join(directory, "metadata.yaml"), metadata);
  await chooseBundle(page, directory);
  await expect(
    page.getByText("metadata.yaml 的 name 字段必须是文本", { exact: true }),
  ).toHaveCount(0);
  await expect(page.getByRole("button", { name: "确认导入" })).toBeEnabled();
});

test("imports a bundle without optional metadata", async ({
  page,
}, testInfo) => {
  await mock(page);
  let files: Record<string, string> | undefined;
  await page.route("**/v1/scenarios", async (route) => {
    if (route.request().method() === "POST") {
      files = route.request().postDataJSON().files;
      return route.fulfill({
        status: 201,
        json: { revision_id: "rev", digest: "rev" },
      });
    }
    return route.fulfill({ json: { scenarios: [] } });
  });
  const directory = testInfo.outputPath("without-metadata");
  await mkdir(path.join(directory, "sysbox"), { recursive: true });
  await writeFile(path.join(directory, "sysbox/main.hcl"), "topology {}");
  await page.goto("/admin/scenarios");
  await page.getByRole("button", { name: "导入赛题" }).click();
  await chooseBundle(page, directory);
  await page.getByRole("button", { name: "确认导入" }).click();
  await expect(page.getByText("赛题导入成功", { exact: true })).toBeVisible();
  expect(Object.keys(files ?? {})).toEqual(["sysbox/main.hcl"]);
});
