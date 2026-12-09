import { test, expect } from "@playwright/test";
import { mock, campaign, assignments } from "./fixtures";

test("Agent credential cannot be created before assignment is active and ready", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/me", (route) =>
    route.fulfill({
      json: {
        campaign_id: "l1",
        team_id: "team-a",
        name: "第一队",
        assignments: [
          { ...assignments[0], active: false, phase: "gone", outcome: null },
        ],
      },
    }),
  );
  await page.goto("/campaigns/l1/challenges/a1");
  await expect(page.getByRole("button", { name: "创建凭据" })).toBeDisabled();
});

test("Agent credential is displayed once and can be revoked", async ({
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
  let issued = false,
    revoked = false;
  await page.route("**/v1/credentials**", async (r) => {
    const request = r.request();
    if (request.method() === "POST") {
      expect(request.postDataJSON()).toEqual({
        name: "赛题 Agent",
        assignment_id: "a1",
      });
      expect(request.headers()["x-csrf-token"]).toBe("csrf-fixture");
      issued = true;
      return r.fulfill({ status: 201, json: { token: "cf_one_time_secret" } });
    }
    if (request.method() === "DELETE") {
      revoked = true;
      return r.fulfill({ status: 204 });
    }
    return r.fulfill({
      json: {
        credentials:
          issued && !revoked
            ? [
                {
                  id: "token1",
                  name: "赛题 Agent",
                  expires_at: "2099-01-01T00:00:00Z",
                },
              ]
            : [],
      },
    });
  });
  await page.goto("/campaigns/l1/challenges/a1");
  await page.getByRole("button", { name: "创建凭据" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(
    page.getByRole("textbox", { name: "Agent API token" }),
  ).toHaveValue("cf_one_time_secret");
  await page.keyboard.press("Escape");
  await expect(page.getByRole("dialog")).not.toBeVisible();
  await page.getByRole("button", { name: "撤销 赛题 Agent" }).click();
  await expect(
    page.getByRole("button", { name: "撤销 赛题 Agent" }),
  ).toHaveCount(0);
  expect(revoked).toBe(true);
});
