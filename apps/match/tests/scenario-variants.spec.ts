import { expect, test } from "@playwright/test";
import { campaign, mock } from "./fixtures";

const scenarios = [
  {
    revision_id: "docker-old",
    name: "同名赛题",
    substrate: "docker",
    published_at: "2026-10-01T00:00:00Z",
  },
  {
    revision_id: "vm-revision",
    name: "同名赛题",
    substrate: "firecracker",
    published_at: "2026-10-02T00:00:00Z",
  },
  {
    revision_id: "docker-new",
    name: "同名赛题",
    substrate: "docker",
    published_at: "2026-10-03T00:00:00Z",
  },
  { revision_id: "unknown-revision", name: "同名赛题" },
];

for (const path of ["/match/admin/scenarios", "/match/admin/campaigns/new"]) {
  test(`same-name revisions display backend and remain selectable at ${path}`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (r) =>
      r.fulfill({ json: { scenarios } }),
    );
    await page.goto(path);
    const vm = page.getByRole("checkbox", {
      name: /同名赛题.*Firecracker.*vm-revision/,
    });
    await expect(vm).toBeVisible();
    await vm.check();
    await expect(vm).toBeChecked();
    await expect(
      page.getByRole("checkbox", { name: /Docker.*docker-old/ }),
    ).not.toBeChecked();
    await expect(
      page.getByRole("checkbox", { name: /Docker.*docker-new/ }),
    ).not.toBeChecked();
    await expect(
      page.getByRole("checkbox", { name: /后端未声明.*unknown-revision/ }),
    ).toBeVisible();
  });
}

for (const mode of ["offensive", "adversarial"]) {
  test(`${mode} campaign imports the exact chosen variant revision`, async ({
    page,
  }) => {
    await mock(page);
    await page.route("**/v1/scenarios", (r) =>
      r.fulfill({ json: { scenarios } }),
    );
    await page.route("**/v1/campaigns/l1", (r) =>
      r.fulfill({ json: { ...campaign, mode } }),
    );
    await page.route("**/v1/campaigns/l1/matches", (r) =>
      r.fulfill({ json: { matches: [] } }),
    );
    let body: { scenarios: { revision_id: string }[] } | undefined;
    await page.route("**/v1/campaigns/l1/scenarios/import", (r) => {
      body = r.request().postDataJSON();
      return r.fulfill({ json: { version: 2, assignment_ids: [] } });
    });
    await page.goto("/match/admin/campaigns/l1/challenges");
    await page.getByRole("button", { name: "导入赛题" }).click();
    const dialog = page.getByRole("dialog", { name: "导入赛题" });
    await dialog
      .getByRole("checkbox", { name: /Firecracker.*vm-revision/ })
      .check();
    await dialog.getByRole("button", { name: "确认导入" }).click();
    await expect
      .poll(() => body?.scenarios.map((s) => s.revision_id))
      .toEqual(["vm-revision"]);
  });
}

test("Match addition reads backend from the published revision, not the display name", async ({
  page,
}) => {
  await mock(page);
  await page.route("**/v1/scenarios", (r) =>
    r.fulfill({ json: { scenarios } }),
  );
  await page.route("**/v1/campaigns/l1", (r) =>
    r.fulfill({
      json: {
        ...campaign,
        mode: "adversarial",
        scenarios: [{ revision_id: "vm-revision", display_name: "管理员改名" }],
      },
    }),
  );
  await page.route("**/v1/campaigns/l1/matches", (r) =>
    r.fulfill({
      json: {
        matches: [
          {
            id: "m1",
            campaign_id: "l1",
            red_team_id: "team-a",
            blue_team_id: "blue",
            max_active_environments: 1,
            environments: [],
          },
        ],
      },
    }),
  );
  await page.goto("/match/admin/campaigns/l1/matches");
  await page.getByRole("button", { name: /红队：第一队/ }).click();
  await page.getByRole("button", { name: "添加赛题", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "添加赛题" });
  await expect(
    dialog.getByRole("checkbox", {
      name: /管理员改名.*Firecracker.*vm-revision/,
    }),
  ).toBeVisible();
});
