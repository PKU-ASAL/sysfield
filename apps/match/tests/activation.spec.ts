import { test, expect } from "@playwright/test";
test("invitation preview does not consume token; explicit confirmation reveals it once", async ({
  page,
}) => {
  const raw = "invite_" + "a".repeat(43);
  let activated = 0;
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, mode: "local", user: null } }),
  );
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
    return r.fulfill({ json: { token: "cf_team_secret", team_id: "t-1" } });
  });
  await page.goto("/auth/activate#invitation=" + raw);
  expect(activated).toBe(0);
  await expect(page).toHaveURL("/auth/activate");
  await page.getByRole("button", { name: "查看邀请队伍" }).click();
  await expect(page.getByText("第一队")).toBeVisible();
  expect(activated).toBe(0);
  await page.getByRole("button", { name: "确认激活并领取 Token" }).click();
  await expect(page.getByLabel("队伍登录 Token")).toHaveValue("cf_team_secret");
  expect(activated).toBe(1);
  await page.reload();
  await expect(page.getByText("邀请链接不完整，请联系管理员。")).toBeVisible();
});
