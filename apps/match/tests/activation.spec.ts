import { test, expect } from "@playwright/test";
test("invitation preview does not consume token; explicit confirmation reveals it once", async ({
  page,
}) => {
  const raw = "invite_" + "a".repeat(43);
  let activated = 0;
  let sessionReads = 0;
  await page.route("**/auth/session", (r) => {
    sessionReads++;
    const selected = {
      campaign_id: "campaign-1",
      campaign_name: "第一场",
      team_id: "t-1",
      team_name: "第一队",
      state: "open",
    };
    return r.fulfill({
      json: activated
        ? {
            enabled: true,
            mode: "local",
            auth_method: "team_token",
            user: { id: "u-1", name: "第一队", role: "contestant" },
            memberships: [selected],
            selected,
            csrf_token: "csrf",
          }
        : { enabled: true, mode: "local", user: null },
    });
  });
  await page.route("**/auth/team/invitation", (r) => {
    expect(r.request().postDataJSON()).toEqual({ invitation: raw });
    return r.fulfill({
      json: {
        team_id: "t-1",
        name: "第一队",
        expires_at: "2099-01-01T00:00:00Z",
      },
    });
  });
  await page.route("**/auth/team/activate", (r) => {
    activated++;
    return r.fulfill({
      json: {
        token: "cf_team_secret",
        team_id: "t-1",
        campaign_id: "campaign-1",
      },
    });
  });
  await page.route("**/v1/contestant/me", (r) =>
    r.fulfill({
      json: {
        campaign_id: "campaign-1",
        team_id: "t-1",
        name: "第一队",
        assignments: [],
      },
    }),
  );
  await page.route("**/v1/campaigns/campaign-1", (r) =>
    r.fulfill({
      json: { id: "campaign-1", name: "第一场", state: "open" },
    }),
  );
  await page.route("**/v1/contestant/campaigns/campaign-1/announcements", (r) =>
    r.fulfill({ json: { announcements: [] } }),
  );
  await page.goto("/auth/activate#invitation=" + raw);
  expect(activated).toBe(0);
  await expect(page).toHaveURL("/auth/activate");
  await page.getByRole("button", { name: "查看邀请队伍" }).click();
  await expect(page.getByText("第一队")).toBeVisible();
  expect(activated).toBe(0);
  await page.getByRole("button", { name: "确认激活并领取 Token" }).click();
  await expect(page.getByLabel("队伍登录 Token")).toHaveValue("cf_team_secret");
  await expect(page.getByRole("link", { name: "进入比赛" })).toHaveAttribute(
    "href",
    "/campaigns/campaign-1/challenges",
  );
  await expect(
    page.getByText("登录会话已建立，无需再次粘贴 Token。"),
  ).toBeVisible();
  expect(activated).toBe(1);
  const readsBeforeEntry = sessionReads;
  await page.getByRole("link", { name: "进入比赛" }).click();
  await expect(page).toHaveURL("/campaigns/campaign-1/challenges");
  await expect.poll(() => sessionReads).toBeGreaterThan(readsBeforeEntry);
  await page.goto("/auth/activate");
  await expect(page.getByText("邀请链接不完整，请联系管理员。")).toBeVisible();
});
