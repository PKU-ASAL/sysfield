import { test, expect } from "@playwright/test";
import { mock, assignments } from "./fixtures";

test("anonymous login exposes a masked team Token field", async ({ page }) => {
  await page.route("**/auth/session", (route) =>
    route.fulfill({ json: { enabled: true, mode: "local", user: null } }),
  );
  await page.goto("/match/auth/continue");
  await expect(page.getByLabel("队伍 Token", { exact: true })).toBeVisible();
  await expect(page.getByLabel("队伍 Token", { exact: true })).toHaveAttribute(
    "type",
    "password",
  );
});

for (const role of ["red", "blue"] as const) {
  for (const mode of ["local", "oidc"] as const) {
    test(`${mode} ${role} Token login returns to the assigned seat`, async ({
      page,
    }) => {
      await mock(page, "contestant");
      await page.route("**/observations/generations", (route) =>
        route.fulfill({ json: { generations: [] } }),
      );
      let signedIn = false;
      await page.route("**/auth/session", (route) =>
        route.fulfill({
          json: {
            enabled: true,
            mode,
            user: signedIn
              ? { id: "team:team-a", name: "第一队", role: "contestant" }
              : null,
            selected: signedIn
              ? { campaign_id: "l1", team_id: "team-a" }
              : null,
            memberships: [],
            csrf_token: signedIn ? "team-csrf" : undefined,
          },
        }),
      );
      await page.route("**/auth/team/join", async (route) => {
        expect(route.request().postDataJSON()).toEqual({
          token: "cf_team_browser_fixture_123456789",
        });
        expect(route.request().headers().origin).toBe("http://127.0.0.1:4179");
        signedIn = true;
        await route.fulfill({ json: { campaign_id: "l1", team_id: "team-a" } });
      });
      await page.route("**/v1/contestant/me", (route) =>
        route.fulfill({
          json: {
            campaign_id: "l1",
            team_id: "team-a",
            name: "第一队",
            assignments: [{ ...assignments[0], seat_role: role }],
          },
        }),
      );
      // Request the opposite view; the server-projected seat determines the destination.
      const requested = `/match/campaigns/l1/${role === "red" ? "observations" : "challenges"}/a1`;
      await page.goto(
        `/match/auth/continue?return_to=${encodeURIComponent(requested)}`,
      );
      await page
        .getByLabel("队伍 Token", { exact: true })
        .fill("  cf_team_browser_fixture_123456789  ");
      await page
        .getByRole("button", { name: "使用队伍 Token 登录", exact: true })
        .click();
      await expect(page).toHaveURL(
        `/match/campaigns/l1/${role === "red" ? "challenges" : "observations"}/a1`,
      );
      if (role === "blue") {
        await expect(
          page.getByRole("heading", { name: "观测工作区" }),
        ).toBeVisible();
        await expect(
          page.getByRole("button", { name: /下载 WireGuard/ }),
        ).toHaveCount(0);
      }
      expect(
        await page.evaluate(() => JSON.stringify({ ...localStorage })),
      ).not.toContain("cf_team_browser_fixture");
    });
  }
}

for (const target of [
  "https://evil.example/",
  "//evil.example/",
  "/\\evil.example/",
  "/match/admin",
  "/match/campaigns/foreign/observations/a1",
  "/match/campaigns/l1/observations/foreign",
  "/match/campaigns/l1/observations/retired",
  "%broken",
]) {
  test(`unsafe or unauthorized return target stays in own campaign: ${target}`, async ({
    page,
  }) => {
    await mock(page, "contestant");
    await page.route("**/observations/generations", (route) =>
      route.fulfill({ json: { generations: [] } }),
    );
    let signedIn = false;
    await page.route("**/auth/session", (route) =>
      route.fulfill({
        json: {
          enabled: true,
          mode: "local",
          user: signedIn
            ? { id: "team:team-a", role: "contestant", name: "T" }
            : null,
          selected: signedIn ? { campaign_id: "l1", team_id: "team-a" } : null,
        },
      }),
    );
    await page.route("**/auth/team/join", async (route) => {
      signedIn = true;
      await route.fulfill({ json: { campaign_id: "l1", team_id: "team-a" } });
    });
    await page.route("**/v1/contestant/me", (route) =>
      route.fulfill({
        json: {
          campaign_id: "l1",
          team_id: "team-a",
          name: "T",
          assignments: [
            ...assignments,
            { ...assignments[0], assignment_id: "retired", retired: true },
          ],
        },
      }),
    );
    await page.goto(
      `/match/auth/continue?return_to=${encodeURIComponent(target)}`,
    );
    await page
      .getByLabel("队伍 Token", { exact: true })
      .fill("cf_team_browser_fixture_123456789");
    await page
      .getByRole("button", { name: "使用队伍 Token 登录", exact: true })
      .click();
    await expect(page).toHaveURL("/match/campaigns/l1/challenges");
  });
}

for (const status of [401, 403, 409, 503]) {
  test(`Token login surfaces HTTP ${status} without navigation`, async ({
    page,
  }) => {
    await page.route("**/auth/session", (route) =>
      route.fulfill({ json: { enabled: true, mode: "local", user: null } }),
    );
    await page.route("**/auth/team/join", (route) =>
      route.fulfill({ status, json: { error: `登录测试错误 ${status}` } }),
    );
    await page.goto("/match/auth/continue");
    await page
      .getByLabel("队伍 Token", { exact: true })
      .fill("cf_team_browser_fixture_123456789");
    await page
      .getByRole("button", { name: "使用队伍 Token 登录", exact: true })
      .click();
    await expect(
      page.getByRole("button", { name: "使用队伍 Token 登录", exact: true }),
    ).toBeEnabled();
    await expect(page).toHaveURL("/match/auth/continue");
    await expect(page.getByRole("alert")).toBeVisible();
  });
}

test("successful redemption retries assignment read without redeeming token twice", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/observations/generations", (route) =>
    route.fulfill({ json: { generations: [] } }),
  );
  let joins = 0,
    reads = 0;
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: joins
          ? { id: "team:team-a", role: "contestant", name: "T" }
          : null,
        selected: joins ? { campaign_id: "l1", team_id: "team-a" } : null,
      },
    }),
  );
  await page.route("**/auth/team/join", async (route) => {
    joins++;
    await route.fulfill({ json: { campaign_id: "l1", team_id: "team-a" } });
  });
  await page.route("**/v1/contestant/me", (route) => {
    reads++;
    return route.fulfill(
      reads === 1
        ? { status: 503, json: { error: "暂时无法读取对局" } }
        : {
            json: {
              campaign_id: "l1",
              team_id: "team-a",
              name: "T",
              assignments: [],
            },
          },
    );
  });
  await page.goto("/match/auth/continue");
  await page
    .getByLabel("队伍 Token", { exact: true })
    .fill("cf_team_browser_fixture_123456789");
  await page
    .getByRole("button", { name: "使用队伍 Token 登录", exact: true })
    .click();
  await expect(
    page.getByRole("button", { name: "重试进入比赛" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "重试进入比赛" }).click();
  await expect(page).toHaveURL("/match/campaigns/l1/challenges");
  expect(joins).toBe(1);
});

for (const role of ["red", "blue"] as const) {
  test(`single ${role} assignment is selected without a return target`, async ({
    page,
  }) => {
    await mock(page, "contestant");
    await page.route("**/observations/generations", (route) =>
      route.fulfill({ json: { generations: [] } }),
    );
    let joined = false;
    await page.route("**/auth/session", (route) =>
      route.fulfill({
        json: {
          enabled: true,
          mode: "local",
          user: joined
            ? { id: "team:team-a", role: "contestant", name: "T" }
            : null,
          selected: joined ? { campaign_id: "l1", team_id: "team-a" } : null,
        },
      }),
    );
    await page.route("**/auth/team/join", async (route) => {
      joined = true;
      await route.fulfill({ json: { campaign_id: "l1", team_id: "team-a" } });
    });
    await page.route("**/v1/contestant/me", (route) =>
      route.fulfill({
        json: {
          campaign_id: "l1",
          team_id: "team-a",
          name: "T",
          assignments: [{ ...assignments[0], seat_role: role }],
        },
      }),
    );
    await page.goto("/match/auth/continue");
    await page
      .getByLabel("队伍 Token", { exact: true })
      .fill("cf_team_browser_fixture_123456789");
    await page
      .getByRole("button", { name: "使用队伍 Token 登录", exact: true })
      .click();
    await expect(page).toHaveURL(
      `/match/campaigns/l1/${role === "blue" ? "observations" : "challenges"}/a1`,
    );
  });
}

test("existing team session can leave account chooser without enrolling again", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/observations/generations", (route) =>
    route.fulfill({ json: { generations: [] } }),
  );
  await page.route("**/auth/session", (route) =>
    route.fulfill({
      json: {
        enabled: true,
        mode: "local",
        user: { id: "team:team-a", role: "contestant", name: "T" },
        selected: { campaign_id: "l1", team_id: "team-a" },
        memberships: [],
      },
    }),
  );
  await page.goto("/match/auth/continue?choose=1");
  await page.getByRole("link", { name: "进入已登录队伍的比赛" }).click();
  await expect(page).toHaveURL("/match/campaigns/l1/challenges");
});
