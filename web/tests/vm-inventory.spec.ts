import { test, expect, type Page } from "@playwright/test";
import { mock } from "./fixtures";

async function mockInventoryPage(page: Page) {
  await mock(page);
  await page.route("**/v1/assignments/a1", route => route.fulfill({ json: {
    assignment_id: "a1", campaign_id: "l1", team_id: "team-a", scenario_revision_id: "rev-1",
    ready_deadline_at: "2099-01-01T00:00:00Z", phase: "ready", outcome: "ready",
    topology: { name: "cf-test-g0", nodes: [] }, conditions: [], events: [],
    failure_class: null, failure_message: null,
  } }));
}

test("admin sees provider-neutral Firecracker and Docker identities", async ({ page }) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", route => route.fulfill({ json: {
    assignment_id: "a1", topology_name: "cf-test-g0", nodes: [
      { resource: "node.vm", name: "vm", provider: "firecracker", external_id: "vm-stable-id", status: "ready", health: "healthy", addresses: ["10.240.1.10"] },
      { resource: "node.router", name: "router", provider: "docker", external_id: "container-stable-id", status: "running", health: "healthy", addresses: ["10.240.1.1"] },
    ],
  } }));
  await page.goto("/admin/campaigns/l1/environments/a1");
  const table = page.getByRole("table", { name: "节点资源" });
  await expect(table.getByText("firecracker", { exact: true })).toBeVisible();
  await expect(table.getByText("docker", { exact: true })).toBeVisible();
  await expect(table.getByText("vm-stable-id", { exact: true })).toBeVisible();
  await expect(table.getByText("10.240.1.10", { exact: true })).toBeVisible();
});

test("default disabled inventory does not alter the environment page", async ({ page }) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", route => route.fulfill({ status: 404 }));
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("当前状态", { exact: true })).toBeVisible();
  await expect(page.getByText("环境拓扑", { exact: true })).toBeVisible();
  await expect(page.getByRole("table", { name: "节点资源" })).toHaveCount(0);
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toHaveCount(0);
});

test("inventory read failure cannot be mistaken for an empty environment", async ({ page }) => {
  await mockInventoryPage(page);
  await page.route("**/v1/assignments/a1/resources", route => route.fulfill({ status: 502, json: { error: "inventory unavailable" } }));
  await page.goto("/admin/campaigns/l1/environments/a1");
  await expect(page.getByText("资源清单暂不可用，请稍后重试。")).toBeVisible();
  await expect(page.getByText("当前没有节点资源。")).toHaveCount(0);
});
