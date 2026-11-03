import { test, expect, type Page } from "@playwright/test";
import { mock } from "./fixtures";

async function expectToastAboveDialog(page: Page, title: string) {
  await expect(page.locator('[data-slot="dialog-content"]')).toBeVisible();
  const message = page
    .locator('[data-slot="toast-title"]')
    .filter({ hasText: title });
  await expect(message).toBeVisible();
  await expect
    .poll(() =>
      message.evaluate((element) => {
        const rect = element.getBoundingClientRect();
        const top = document.elementFromPoint(
          rect.x + rect.width / 2,
          rect.y + rect.height / 2,
        );
        const toast = element.closest('[data-slot="toast"]');
        return toast !== null && top !== null && toast.contains(top);
      }),
    )
    .toBe(true);
}

test("copying Agent credentials keeps the notification above the open dialog", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText: async () => {} },
    });
  });
  await page.route("**/v1/credentials", (route) =>
    route.fulfill({ status: 201, json: { token: "test-agent-token" } }),
  );
  await page.goto("/match/campaigns/l1/challenges/a1");
  await page.getByRole("button", { name: "创建凭据" }).click();
  await page.getByRole("button", { name: "复制凭据" }).click();
  await expectToastAboveDialog(page, "已复制");
});

test("team creation notification stays clear when another dialog opens", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/campaigns/l1/teams", (route) =>
    route.fulfill({ json: { team_id: "new-team" } }),
  );
  await page.goto("/match/admin/campaigns/l1/participants");
  async function openDialog() {
    await page.getByRole("button", { name: "添加队伍" }).click();
    await page.getByRole("menuitem", { name: "新建队伍" }).click();
  }
  await openDialog();
  await page.getByRole("button", { name: "创建队伍" }).click();
  await expect(page.locator('[data-slot="dialog-content"]')).not.toBeVisible();
  await openDialog();
  await expectToastAboveDialog(page, "队伍已创建");
});
