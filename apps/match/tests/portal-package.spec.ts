import { test, expect } from "@playwright/test";
import { mock, assignments } from "./fixtures";

const portalCredential = {
  id: "portal-1",
  name: "选手门户",
  expires_at: "2099-01-01T00:00:00Z",
  principal: {
    kind: "user",
    scopes: ["portal:read", "flag:submit"],
    bounds: { campaign_id: "l1", team_id: "team-a" },
  },
};

test("red seat downloads the portal SKILL and can revoke its credential", async ({
  page,
}) => {
  await mock(page, "contestant");
  let issued = false;
  let revoked = false;
  await page.route("**/v1/contestant/portal-package", async (route) => {
    const request = route.request();
    expect(request.method()).toBe("POST");
    expect(request.headers()["x-csrf-token"]).toBe("csrf-fixture");
    expect(request.headers()["authorization"]).toBeUndefined();
    issued = true;
    return route.fulfill({
      json: {
        bundle_zip_base64: "UEsFBgAAAAAAAAAAAAAAAAAAAAAAAA==",
        credential: portalCredential,
      },
    });
  });
  await page.route("**/v1/credentials**", async (route) => {
    const request = route.request();
    if (request.method() === "DELETE") {
      expect(request.url()).toContain("/v1/credentials/portal-1");
      expect(request.headers()["x-csrf-token"]).toBe("csrf-fixture");
      revoked = true;
      return route.fulfill({ status: 204 });
    }
    return route.fulfill({
      json: {
        credentials: issued && !revoked ? [portalCredential] : [],
      },
    });
  });

  await page.goto("/campaigns/l1/challenges");
  await expect(
    page.getByRole("link", { name: "平台使用 SKILL" }),
  ).toBeVisible();
  await page.getByRole("link", { name: "平台使用 SKILL" }).click();
  await expect(
    page.getByRole("heading", { name: "平台使用 SKILL" }),
  ).toBeVisible();
  await expect(page.getByText("还没有有效的操作凭据")).toBeVisible();

  await page
    .getByRole("button", { name: "下载平台使用 SKILL", exact: true })
    .click();
  const dialog = page.getByRole("alertdialog");
  await expect(dialog).toBeVisible();
  await expect(dialog).toContainText("签发新的选手端操作凭据？");
  const downloadPromise = page.waitForEvent("download");
  await dialog.getByRole("button", { name: "确认" }).click();
  const download = await downloadPromise;
  expect(download.suggestedFilename()).toBe("sysfield-portal-package.zip");

  await expect(page.getByText("选手门户", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "撤销 选手门户" }).click();
  await expect(page.getByText("还没有有效的操作凭据")).toBeVisible();
  expect(revoked).toBe(true);
});

test("a blue-only team does not see or open the portal SKILL page", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [{ ...assignments[0], seat_role: "blue" }],
      },
    }),
  );

  await page.goto("/campaigns/l1/portal");
  await expect(page).toHaveURL(/\/campaigns\/l1\/challenges$/);
  await expect(page.getByRole("link", { name: "平台使用 SKILL" })).toHaveCount(
    0,
  );
});
