import http from "node:http";
import process from "node:process";
import { URL } from "node:url";

const port = 5181;
const roles = new Set(["admin", "red", "blue"]);
const campaign = {
  id: "l1",
  name: "秋季攻防演练",
  mode: "offensive",
  state: "open",
  disclosure: "high",
  window_open_at: "2026-01-01T00:00:00Z",
  window_close_at: "2099-01-01T00:00:00Z",
  teams: [
    { id: "team-red", name: "红队 · 北辰" },
    { id: "team-blue", name: "蓝队 · 经纬" },
  ],
  scenarios: [{ revision_id: "rev-1", display_name: "边界门户" }],
};
const assignment = {
  assignment_id: "a1",
  team_id: "team-red",
  scenario_revision_id: "rev-1",
  display_name: "边界门户",
  seat_role: "red",
  generation: 1,
  topology_name: "cf-l1-team-red-rev1-g1",
  phase: "ready",
  outcome: "ready",
  failure_class: null,
  failure_message: null,
  active: true,
  ordinal: 0,
  ready_deadline_at: "2099-01-01T00:00:00Z",
};
const match = {
  id: "match-a1",
  campaign_id: "l1",
  assignment_id: "a1",
  finalized: true,
  seats: [
    { id: "seat-red", team_id: "team-red", role: "red" },
    { id: "seat-blue", team_id: "team-blue", role: "blue" },
  ],
};
const generations = [
  {
    assignment_id: "a1",
    generation: 0,
    started_at: "2026-10-09T08:00:00Z",
    ended_at: "2026-10-09T10:00:00Z",
    topology: "cf-l1-team-red-rev1-g0",
    released: true,
  },
  {
    assignment_id: "a1",
    generation: 1,
    started_at: "2026-10-09T10:00:00Z",
    topology: "cf-l1-team-red-rev1-g1",
    released: false,
  },
];

function json(response, value, status = 200) {
  response.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
  });
  response.end(JSON.stringify(value));
}

function roleFor(request) {
  return (
    request.headers.cookie?.match(
      /(?:^|;\s*)cf_demo_role=(admin|red|blue)(?:;|$)/,
    )?.[1] ?? null
  );
}

const server = http.createServer((request, response) => {
  const url = new URL(request.url ?? "/", `http://127.0.0.1:${port}`);
  const path = url.pathname;
  const role = roleFor(request);
  if (path.startsWith("/demo/")) {
    const chosen = path.slice("/demo/".length);
    if (!roles.has(chosen))
      return json(response, { error: "Unknown demo role" }, 404);
    response.writeHead(302, {
      "Set-Cookie": `cf_demo_role=${chosen}; Path=/; SameSite=Lax; HttpOnly`,
      Location:
        chosen === "admin"
          ? "/admin/campaigns/l1/participants"
          : chosen === "red"
            ? "/campaigns/l1/challenges/a1"
            : "/campaigns/l1/observations/a1",
    });
    return response.end();
  }
  if (path === "/auth/session") {
    if (!role)
      return json(response, {
        enabled: true,
        mode: "oidc",
        user: null,
        memberships: [],
        selected: null,
      });
    const admin = role === "admin";
    const team = role === "blue" ? campaign.teams[1] : campaign.teams[0];
    const membership = {
      campaign_id: "l1",
      campaign_name: campaign.name,
      team_id: team.id,
      team_name: team.name,
      state: "open",
    };
    return json(response, {
      enabled: true,
      mode: "oidc",
      user: {
        id: `demo-${role}`,
        name: admin ? "演示管理员" : team.name,
        role: admin ? "admin" : "contestant",
      },
      memberships: admin ? [] : [membership],
      selected: admin ? null : membership,
      csrf_token: "demo-csrf",
    });
  }
  if (path === "/auth/logout" || path === "/auth/team/logout") {
    response.writeHead(200, {
      "Set-Cookie": "cf_demo_role=; Path=/; Max-Age=0",
      "Content-Type": "application/json",
    });
    return response.end("{}");
  }
  if (path === "/v1/contestant/me") {
    if (role !== "red" && role !== "blue")
      return json(response, { error: "Select a contestant demo" }, 403);
    return json(response, {
      campaign_id: "l1",
      team_id: role === "red" ? "team-red" : "team-blue",
      name: role === "red" ? "红队 · 北辰" : "蓝队 · 经纬",
      assignments: [{ ...assignment, seat_role: role }],
    });
  }
  if (path === "/v1/campaigns")
    return json(response, { campaigns: [campaign] });
  if (path === "/v1/campaigns/l1") return json(response, campaign);
  if (path === "/v1/campaigns/l1/matches")
    return json(response, { matches: [match] });
  if (path === "/v1/campaigns/l1/assignments")
    return json(response, {
      campaign_id: "l1",
      ready_count: 1,
      failed_count: 0,
      assignments: [assignment],
    });
  if (path === "/v1/campaigns/l1/teams")
    return json(response, { teams: campaign.teams });
  if (path === "/v1/campaigns/l1/access-code")
    return json(response, { access_code: "demo-only", configured: true });
  if (path === "/v1/scenarios")
    return json(response, {
      scenarios: [{ revision_id: "rev-1", name: "边界门户", difficulty: "L1" }],
    });
  if (path === "/v1/scenarios/rev-1")
    return json(response, {
      revision_id: "rev-1",
      name: "边界门户",
      difficulty: "L1",
      description: "检查边界服务的输入处理。",
      task_low: "分析目标服务并提交 flag。",
      task_mid: "分析目标服务并提交 flag。",
      task_high: "分析目标服务并提交 flag。",
      flags: [{ name: "flag", node: "web", value: 100 }],
    });
  if (path === "/v1/contestant/campaigns/l1/announcements")
    return json(response, { announcements: [] });
  if (path === "/v1/contestant/scores")
    return json(response, { name: "红队 · 北辰", pos: 1, score: 100 });
  if (path === "/v1/contestant/scoreboard")
    return json(response, {
      standings: [
        {
          campaign_id: "l1",
          name: "红队 · 北辰",
          pos: 1,
          score: 100,
          members: [],
        },
      ],
    });
  if (path === "/v1/contestant/scoreboard/history")
    return json(response, { series: [] });
  if (path === "/v1/contestant/sla")
    return json(response, {
      campaign_id: "l1",
      window_seconds: 3600,
      environments: [],
    });
  if (path === "/v1/contestant/assignments/a1/progress")
    return json(response, {
      items: [{ name: "flag", solved: true, awarded_score: 100 }],
      solved: 1,
      score: 100,
    });
  if (path === "/v1/credentials") return json(response, { credentials: [] });
  if (path === "/v1/assignments/a1/reset-requests")
    return json(response, {
      requests: [
        {
          id: "reset-demo",
          status: "succeeded",
          reason: "演示重置",
          old_generation: 0,
          new_generation: 1,
        },
      ],
    });
  if (path === "/v1/assignments/a1/observations/generations")
    return json(response, { generations });
  if (path === "/v1/assignments/a1/observations/stream") {
    const now = String(Date.now() * 1_000_000);
    return json(response, {
      status: "success",
      data: {
        resultType: "streams",
        result: [
          {
            stream: {
              topology: generations[1].topology,
              event_type: "process_exec",
            },
            values: [
              [
                now,
                JSON.stringify({
                  process_exec: { process: { binary: "/usr/bin/curl" } },
                }),
              ],
            ],
          },
        ],
      },
      pagination: { has_more: false, start: now, end: now },
    });
  }
  if (path === "/v1/assignments/a1/observations/export") {
    response.writeHead(200, {
      "Content-Type": "application/x-ndjson",
      "Cache-Control": "no-store",
    });
    return response.end(
      '{"type":"event","sequence":1,"offset":0,"event":{"process_exec":{"process":{"binary":"/usr/bin/curl"}}}}\n{"type":"checkpoint","count":1,"complete":true,"snapshot":{"prefix_digest":"demo"}}\n',
    );
  }
  if (path === "/v1/assignments/a1")
    return json(response, {
      ...assignment,
      campaign_id: "l1",
      conditions: [],
      events: [],
      topology: {
        name: assignment.topology_name,
        nodes: [{ name: "web", address: "10.42.0.10", state: "running" }],
      },
    });
  if (path === "/v1/assignments/a1/resources")
    return json(response, { assignment_id: "a1", resources: [] });
  if (path.startsWith("/v1/platform/"))
    return json(response, {
      nodes: [],
      points: [],
      resources: [],
      instance_id: "demo",
    });
  if (
    request.method === "POST" &&
    path === "/v1/contestant/assignments/a1/activate"
  )
    return json(response, { activated: "a1" });
  if (
    request.method === "POST" &&
    path === "/v1/contestant/assignments/a1/provision"
  )
    return json(response, { assignment_id: "a1", bundle_zip_base64: "" });
  return json(response, { error: `No demo response for ${path}` }, 404);
});

server.listen(port, "127.0.0.1", () => {
  process.stdout.write(`CyberField local demo API: http://127.0.0.1:${port}\n`);
});
