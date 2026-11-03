import { test, expect, type Page } from "@playwright/test";
import { mock } from "./fixtures";

async function mockInventoryPage(page: Page) {
  await mock(page);
  await page.route("**/v1/assignments/a1", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        campaign_id: "l1",
        team_id: "team-a",
        scenario_revision_id: "rev-1",
        ready_deadline_at: "2099-01-01T00:00:00Z",
        phase: "ready",
        outcome: "ready",
        topology: { name: "cf-test-g0", nodes: [] },
        conditions: [],
        events: [],
        failure_class: null,
        failure_message: null,
      },
    }),
  );
}

test("admin sees provider-neutral Firecracker and Docker identities", async ({
  page,
}) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        topology_name: "cf-test-g0",
        nodes: [
          {
            resource: "node.vm",
            name: "vm",
            provider: "firecracker",
            external_id: "vm-stable-id",
            status: "ready",
            health: "healthy",
            addresses: ["10.240.1.10"],
          },
          {
            resource: "node.router",
            name: "router",
            provider: "docker",
            external_id: "container-stable-id",
            status: "running",
            health: "healthy",
            addresses: ["10.240.1.1"],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  const table = page.getByRole("table", { name: "节点资源" });
  await expect(table.getByText("firecracker", { exact: true })).toBeVisible();
  await expect(table.getByText("docker", { exact: true })).toBeVisible();
  await expect(table.getByText("vm-stable-id", { exact: true })).toBeVisible();
  await expect(table.getByText("10.240.1.10", { exact: true })).toBeVisible();
});

test("node resource table stays readable on a narrow viewport", async ({
  page,
}) => {
  await page.setViewportSize({ width: 375, height: 800 });
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        topology_name: "cf-test-g0",
        nodes: [
          {
            resource: "node.web",
            name: "web",
            provider: "docker",
            external_id: "demo-web",
            status: "ready",
            health: "healthy",
            addresses: ["10.42.0.10"],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  const table = page.getByRole("table", { name: "节点资源" });
  await expect(
    table.getByRole("columnheader", { name: "资源标识" }),
  ).toBeVisible();
  expect(
    (await table.getByRole("columnheader", { name: "节点" }).boundingBox())!
      .width,
  ).toBeGreaterThan(40);
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth),
  ).toBeLessThanOrEqual(375);
});

test("default disabled inventory does not alter the environment page", async ({
  page,
}) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({ status: 404 }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("当前状态", { exact: true })).toBeVisible();
  await expect(page.getByText("环境拓扑", { exact: true })).toBeVisible();
  await expect(page.getByRole("table", { name: "节点资源" })).toHaveCount(0);
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toHaveCount(0);
});

test("inventory read failure cannot be mistaken for an empty environment", async ({
  page,
}) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({ status: 502, json: { error: "inventory unavailable" } }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toBeVisible();
  await expect(page.getByText("当前没有节点资源。")).toHaveCount(0);
});

test("empty inventory is distinct from a read failure", async ({ page }) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a1",
        topology_name: "cf-test-g0",
        nodes: [],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(
    page.getByText("当前没有节点资源。", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table", { name: "节点资源" })).toHaveCount(0);
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toHaveCount(0);
});

test("an assignment from another campaign never requests inventory", async ({
  page,
}) => {
  await mockInventoryPage(page);
  const requests: string[] = [];
  page.on("request", (request) => {
    if (
      request.url().endsWith("/resources") ||
      request.url().endsWith("/reset-requests")
    )
      requests.push(request.url());
  });
  await page.goto("/match/admin/campaigns/l2/environments/a1");
  await expect(
    page.getByText("该环境不属于当前比赛", { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole("table", { name: "节点资源" })).toHaveCount(0);
  expect(requests).toEqual([]);
});

test("inventory returned for another assignment is rejected", async ({
  page,
}) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a2",
        topology_name: "cf-other-g0",
        nodes: [
          {
            resource: "node.vm",
            name: "other-team-vm",
            provider: "firecracker",
            external_id: "other-team-id",
            status: "ready",
            health: "healthy",
            addresses: [],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toBeVisible();
  await expect(page.getByText("other-team-id", { exact: true })).toHaveCount(0);
});

test("a delayed inventory response cannot replace the newly selected assignment", async ({
  page,
}) => {
  await mockInventoryPage(page);
  let releaseOldResponse!: () => void;
  const oldResponse = new Promise<void>((resolve) => {
    releaseOldResponse = resolve;
  });
  await page.route("**/v1/assignments/a1/resources", async (route) => {
    await oldResponse;
    await route.fulfill({
      json: {
        assignment_id: "a1",
        topology_name: "cf-test-g0",
        nodes: [
          {
            resource: "node.vm",
            name: "old-vm",
            provider: "firecracker",
            external_id: "old-resource-id",
            status: "ready",
            health: "healthy",
            addresses: [],
          },
        ],
      },
    });
  });
  await page.route("**/v1/assignments/a2", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a2",
        campaign_id: "l1",
        team_id: "team-a",
        scenario_revision_id: "rev-2",
        ready_deadline_at: "2099-01-01T00:00:00Z",
        phase: "ready",
        outcome: "ready",
        topology: { name: "cf-second-g0", nodes: [] },
        conditions: [],
        events: [],
        failure_class: null,
        failure_message: null,
      },
    }),
  );
  await page.route("**/v1/assignments/a2/resources", (route) =>
    route.fulfill({
      json: {
        assignment_id: "a2",
        topology_name: "cf-second-g0",
        nodes: [
          {
            resource: "node.vm",
            name: "new-vm",
            provider: "docker",
            external_id: "new-resource-id",
            status: "ready",
            health: "healthy",
            addresses: [],
          },
        ],
      },
    }),
  );
  const oldRequest = page.waitForRequest("**/v1/assignments/a1/resources");
  await page.goto("/match/admin/campaigns/l1/environments/a1");
  await oldRequest;
  // Exercise React Router's identity change without a full document reload.
  await page.evaluate(() => {
    window.history.pushState(
      {},
      "",
      "/match/admin/campaigns/l1/environments/a2",
    );
    window.dispatchEvent(new PopStateEvent("popstate"));
  });
  await expect(
    page.getByText("new-resource-id", { exact: true }),
  ).toBeVisible();
  const oldFinished = page.waitForResponse("**/v1/assignments/a1/resources");
  releaseOldResponse();
  await oldFinished;
  await expect(
    page.getByText("new-resource-id", { exact: true }),
  ).toBeVisible();
  await expect(page.getByText("old-resource-id", { exact: true })).toHaveCount(
    0,
  );
});
