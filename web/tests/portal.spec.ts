import { test, expect } from "@playwright/test";
import { mock } from "./fixtures";

test("public home and five subpages are available without login", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({ json: { enabled: true, user: null } }),
  );
  let requests = 0;
  await page.route("**/v1/contestant/campaigns", (r) => {
    requests++;
    return r.fulfill({ json: { campaigns: [] } });
  });
  await page.goto("/");
  await expect(
    page.getByRole("heading", { name: /在这里参加\s*安全比赛/ }),
  ).toBeVisible();
  await expect(page.getByText("登录后查看活跃比赛")).toBeVisible();
  for (const [name, path, heading] of [
    ["比赛", "/competitions", "比赛"],
    ["产品", "/product", "CyberField 能做什么"],
    ["评测", "/evaluation", "评测与计分"],
    ["贡献", "/contribute", "参与贡献"],
    ["关于", "/about", "关于 CyberField"],
  ]) {
    await page
      .getByRole("navigation", { name: "网站导航" })
      .getByRole("link", { name, exact: true })
      .click();
    await expect(page).toHaveURL(new RegExp(path + "$"));
    await expect(
      page.getByRole("heading", { name: heading, exact: true, level: 1 }),
    ).toBeVisible();
  }
  expect(requests).toBe(0);
});

test("hero only displays open competitions and preserves campaign auth destination", async ({
  page,
}) => {
  await mock(page, "contestant");
  await page.route("**/v1/contestant/campaigns", (r) =>
    r.fulfill({
      json: {
        campaigns: [
          {
            id: "live",
            name: "正在进行的比赛",
            state: "open",
            mode: "offensive",
            joined: true,
            assignment_count: 2,
          },
          {
            id: "old",
            name: "已归档比赛",
            state: "archived",
            joined: true,
            assignment_count: 1,
          },
        ],
      },
    }),
  );
  await page.goto("/");
  await expect(
    page.getByRole("link", { name: /正在进行的比赛/ }),
  ).toBeVisible();
  await expect(page.getByText("已归档比赛")).toHaveCount(0);
  await expect(
    page.getByRole("link", { name: /正在进行的比赛/ }),
  ).toHaveAttribute("href", /auth\/continue\?return_to=/);
});

test("empty and failed competition states are distinct and failure is retryable", async ({
  page,
}) => {
  await mock(page, "contestant");
  let failed = true;
  await page.route("**/v1/contestant/campaigns", (r) =>
    failed
      ? r.fulfill({ status: 503, json: { error: "列表暂时不可用" } })
      : r.fulfill({ json: { campaigns: [] } }),
  );
  await page.goto("/");
  await expect(page.getByText("比赛列表暂时无法加载")).toBeVisible();
  failed = false;
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await expect(page.getByText("暂无进行中的比赛")).toBeVisible();
});

test("explicit signup keeps the chooser and legacy team sessions skip user-only lists", async ({
  page,
}) => {
  await page.route("**/auth/session", (r) =>
    r.fulfill({
      json: {
        enabled: true,
        user: { id: "team:one", role: "contestant", name: "队伍" },
        selected: { campaign_id: "legacy", team_id: "one" },
      },
    }),
  );
  let requests = 0;
  await page.route("**/v1/contestant/campaigns", (r) => {
    requests++;
    return r.fulfill({ status: 401, json: { error: "unauthorized" } });
  });
  await page.goto("/competitions");
  await expect(
    page.getByRole("link", { name: "使用比赛码报名" }),
  ).toHaveAttribute("href", "/auth/continue?choose=1");
  await expect(
    page.getByRole("link", { name: "进入队伍比赛" }),
  ).toHaveAttribute("href", "/campaigns/legacy/challenges");
  expect(requests).toBe(0);
});
