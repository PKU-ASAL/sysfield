"use strict";

// ---- tiny helpers ---------------------------------------------------------

const $ = (sel) => document.querySelector(sel);

async function api(path, opts = {}) {
  const init = { method: opts.method || "GET", headers: {} };
  if (opts.body !== undefined) {
    init.method = init.method || "POST";
    init.headers["Content-Type"] = "application/json";
    init.body = JSON.stringify(opts.body);
  }
  const res = await fetch(path, init);
  let data = null;
  const text = await res.text();
  if (text) {
    try { data = JSON.parse(text); } catch { data = { raw: text }; }
  }
  if (!res.ok) {
    const msg = data && data.error ? data.error : `${res.status} ${res.statusText}`;
    throw new Error(msg);
  }
  return data;
}

let toastTimer = null;
function toast(msg, kind = "ok") {
  const el = $("#toast");
  el.textContent = msg;
  el.className = "toast " + (kind === "error" ? "error" : "ok");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, 3200);
}

function escapeHtml(s) {
  return String(s == null ? "" : s)
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;").replace(/'/g, "&#39;");
}

function fmtTime(iso) {
  if (!iso) return "—";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return String(iso);
  return d.toLocaleString("zh-CN", { hour12: false });
}

function toLocalInputValue(d) {
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// ---- pills ---------------------------------------------------------------

const PHASE_PILL = { converging: "warn", ready: "ok", failed: "bad", gone: "info" };
const PHASE_LABEL = { converging: "收敛中", ready: "就绪", failed: "失败", gone: "已消失" };

const STATE_PILL = {
  draft: "info", committed: "accent", open: "ok", closed: "warn",
  archived: "info", discarded: "bad",
};
const STATE_LABEL = {
  draft: "草稿", committed: "已提交", open: "进行中", closed: "已关闭",
  archived: "已归档", discarded: "已废弃",
};

function pill(text, kind) {
  return `<span class="pill pill-${kind}">${escapeHtml(text)}</span>`;
}

function statePill(state) {
  const kind = STATE_PILL[state] || "info";
  const label = STATE_LABEL[state] || state;
  return pill(label, kind);
}

function phasePill(phase) {
  const kind = PHASE_PILL[phase] || "info";
  const label = PHASE_LABEL[phase] || phase;
  return pill(label, kind);
}

// ---- view switching ------------------------------------------------------

function showView(name) {
  ["campaigns", "build", "detail", "scoreboard", "sla"].forEach((v) => {
    $("#view-" + v).classList.toggle("hidden", v !== name);
  });
  document.querySelectorAll(".tab").forEach((t) => {
    t.classList.toggle("active", t.dataset.view === name);
  });
  stopPolling();
  stopSlaPolling();
  if (name === "detail") startPolling();
  if (name === "sla") startSlaPolling();
}

document.querySelectorAll("[data-view]").forEach((el) => {
  el.addEventListener("click", () => {
    const name = el.dataset.view;
    if (name === "build") prepareBuildForm();
    if (name === "campaigns") loadCampaigns();
    if (name === "scoreboard") prepareScoreboard();
    if (name === "sla") prepareSla();
    showView(name);
  });
});

// ---- campaigns list ------------------------------------------------------

async function loadCampaigns() {
  const tbody = $("#campaigns-tbody");
  try {
    const data = await api("/v1/campaigns");
    const camps = data.campaigns || [];
    $("#campaigns-empty").hidden = camps.length > 0;
    $("#campaigns-refresh-hint").textContent = `共 ${camps.length} 场 · ${new Date().toLocaleTimeString("zh-CN", { hour12: false })}`;
    tbody.innerHTML = camps.map((c) => {
      const open = c.window_open_at ? fmtTime(c.window_open_at) : "—";
      const close = c.window_close_at ? fmtTime(c.window_close_at) : "—";
      const canOpen = c.state === "committed";
      const canArchive = c.state === "open" || c.state === "committed";
      return `<tr>
        <td><span class="id-chip">${escapeHtml(c.id)}</span></td>
        <td>${escapeHtml(c.name)}</td>
        <td>${statePill(c.state)}</td>
        <td>${escapeHtml(c.disclosure || "low")}</td>
        <td class="muted">${escapeHtml(open)}<br>→ ${escapeHtml(close)}</td>
        <td style="white-space:nowrap">
          <button class="btn btn-sm" data-action="detail" data-id="${escapeHtml(c.id)}">详情</button>
          <button class="btn btn-sm" data-action="open" data-id="${escapeHtml(c.id)}" ${canOpen ? "" : "disabled"}>开赛</button>
          <button class="btn btn-sm" data-action="archive" data-id="${escapeHtml(c.id)}" ${canArchive ? "" : "disabled"}>归档</button>
        </td>
      </tr>`;
    }).join("");
  } catch (err) {
    toast("加载比赛列表失败: " + err.message, "error");
  }
}

$("#campaigns-refresh").addEventListener("click", loadCampaigns);

$("#campaigns-tbody").addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-action]");
  if (!btn) return;
  const id = btn.dataset.id;
  const action = btn.dataset.action;
  try {
    if (action === "detail") {
      openDetail(id);
    } else if (action === "open") {
      await api(`/v1/campaigns/${encodeURIComponent(id)}/open`, { method: "POST" });
      toast(`已开赛 ${id}`);
      loadCampaigns();
    } else if (action === "archive") {
      await api(`/v1/campaigns/${encodeURIComponent(id)}/archive`, { method: "POST" });
      toast(`已归档 ${id}`);
      loadCampaigns();
    }
  } catch (err) {
    toast(`${action} 失败: ${err.message}`, "error");
  }
});

// ---- build form ----------------------------------------------------------

let scenariosCache = [];

function addTeamRow(id = "", name = "") {
  const div = document.createElement("div");
  div.className = "team-row";
  div.innerHTML = `
    <input class="team-id" placeholder="team_id（如 team-a）" value="${escapeHtml(id)}">
    <input class="team-name" placeholder="队伍名（如 Team A）" value="${escapeHtml(name)}">
    <button type="button" class="btn btn-sm btn-danger team-remove">删</button>`;
  div.querySelector(".team-remove").addEventListener("click", () => div.remove());
  $("#team-rows").appendChild(div);
}

function renderScenarioPicks() {
  const box = $("#scenario-picks");
  const empty = $("#scenario-picks-empty");
  empty.hidden = scenariosCache.length > 0;
  box.innerHTML = scenariosCache.map((s) => `
    <label class="pick">
      <input type="checkbox" value="${escapeHtml(s.revision_id)}" data-name="${escapeHtml(s.name || "")}">
      <span>
        <span class="pick-name">${escapeHtml(s.name || s.revision_id)}</span>
        ${s.difficulty ? `<span class="pick-diff">· ${escapeHtml(s.difficulty)}</span>` : ""}
        <br><span class="mono pick-diff" title="${escapeHtml(s.revision_id)}">${escapeHtml(shortRev(s.revision_id))}</span>
      </span>
    </label>`).join("");
  box.querySelectorAll(".pick").forEach((p) => {
    p.addEventListener("click", () => p.classList.toggle("selected"));
  });
}

// shortRev truncates a content-addressed revision id (sha256:<64 hex>) to a
// compact sha256:<8 hex>… preview; the full id stays in the element's title.
function shortRev(id) {
  const m = String(id || "").match(/^(sha256:[0-9a-f]{8})/);
  return m ? m[1] + "…" : String(id || "");
}

async function prepareBuildForm() {
  $("#team-rows").innerHTML = "";
  addTeamRow("team-a", "Team A");
  try {
    const data = await api("/v1/scenarios");
    scenariosCache = data.scenarios || [];
    renderScenarioPicks();
  } catch (err) {
    scenariosCache = [];
    renderScenarioPicks();
    toast("加载赛题列表失败: " + err.message, "error");
  }
  // default time window: open in 5m, close in 3h, ready in 30m
  const now = new Date();
  $("#f-window-open").value = toLocalInputValue(new Date(now.getTime() + 5 * 60 * 1000));
  $("#f-window-close").value = toLocalInputValue(new Date(now.getTime() + 3 * 60 * 60 * 1000));
  $("#f-ready-deadline").value = toLocalInputValue(new Date(now.getTime() + 30 * 60 * 1000));
}

$("#add-team").addEventListener("click", () => addTeamRow());

$("#build-form").addEventListener("submit", async (e) => {
  e.preventDefault();
  const teams = [...document.querySelectorAll(".team-row")].map((row) => ({
    id: row.querySelector(".team-id").value.trim(),
    name: row.querySelector(".team-name").value.trim(),
  })).filter((t) => t.id);

  const scenarios = [...document.querySelectorAll("#scenario-picks input:checked")].map((el) => ({
    revision_id: el.value,
    display_name: el.dataset.name || el.value,
  }));

  if (scenarios.length === 0) { toast("请至少勾选一个赛题", "error"); return; }
  if (teams.length === 0) { toast("请至少填一支队伍", "error"); return; }

  const toISO = (v) => v ? new Date(v).toISOString() : null;
  const body = {
    campaign_id: $("#f-campaign-id").value.trim(),
    name: $("#f-name").value.trim(),
    disclosure: $("#f-disclosure").value,
    teams,
    scenarios,
    window_open_at: toISO($("#f-window-open").value),
    window_close_at: toISO($("#f-window-close").value),
    ready_deadline_at: toISO($("#f-ready-deadline").value),
  };

  const btn = $("#build-submit");
  btn.disabled = true;
  $("#build-hint").textContent = "提交中…";
  try {
    const res = await api("/v1/campaigns", { method: "POST", body });
    toast(`建赛成功：${res.campaign_id}（${res.assignment_count} 个环境）`);
    $("#build-form").reset();
    showView("campaigns");
    loadCampaigns();
  } catch (err) {
    toast("建赛失败: " + err.message, "error");
  } finally {
    btn.disabled = false;
    $("#build-hint").textContent = "";
  }
});

// ---- detail --------------------------------------------------------------

let currentCampaign = null;
let pollTimer = null;

async function openDetail(id) {
  currentCampaign = id;
  showView("detail");
  await refreshDetail();
  startPolling();
}

function startPolling() {
  clearInterval(pollTimer);
  pollTimer = setInterval(refreshAssignments, 15000);
}

function stopPolling() {
  clearInterval(pollTimer);
  pollTimer = null;
}

async function refreshDetail() {
  try {
    const d = await api(`/v1/campaigns/${encodeURIComponent(currentCampaign)}`);
    $("#detail-title").textContent = `${d.name} `;
    $("#detail-state").className = "pill pill-" + (STATE_PILL[d.state] || "info");
    $("#detail-state").textContent = STATE_LABEL[d.state] || d.state;

    $("#detail-open").disabled = d.state !== "committed";
    $("#detail-archive").disabled = !(d.state === "open" || d.state === "committed");

    $("#detail-teams").innerHTML = (d.teams || []).map((t) =>
      `<li><span class="who">${escapeHtml(t.name)}</span><span class="what">${escapeHtml(t.id)}</span></li>`).join("")
      || `<li class="muted">无</li>`;

    $("#detail-scenarios").innerHTML = (d.scenarios || []).map((s) =>
      `<li><span class="who">${escapeHtml(s.display_name)}</span><span class="what">${escapeHtml(s.revision_id)}</span></li>`).join("")
      || `<li class="muted">无</li>`;
  } catch (err) {
    toast("加载详情失败: " + err.message, "error");
  }
  await refreshAssignments();
}

async function refreshAssignments() {
  if (!currentCampaign) return;
  try {
    const d = await api(`/v1/campaigns/${encodeURIComponent(currentCampaign)}/assignments`);
    const asgs = d.assignments || [];
    $("#stat-ready").textContent = d.ready_count ?? 0;
    $("#stat-failed").textContent = d.failed_count ?? 0;
    $("#stat-total").textContent = asgs.length;
    $("#detail-poll-hint").textContent = `15s 轮询 · ${new Date().toLocaleTimeString("zh-CN", { hour12: false })}`;

    $("#assignments-tbody").innerHTML = asgs.map((a) => `
      <tr>
        <td><span class="id-chip">${escapeHtml(a.assignment_id)}</span></td>
        <td>${escapeHtml(a.team_id)}</td>
        <td class="mono">${escapeHtml(a.scenario_revision_id)}</td>
        <td>${phasePill(a.phase)}</td>
        <td>${a.outcome ? pill(a.outcome, a.outcome === "ready" ? "ok" : a.outcome === "failed" ? "bad" : "info") : "—"}</td>
        <td class="muted" style="max-width:260px">${escapeHtml(a.failure_message || "")}</td>
        <td style="white-space:nowrap">
          <button class="btn btn-sm" data-reset="${escapeHtml(a.assignment_id)}">重置</button>
        </td>
      </tr>`).join("");
  } catch (err) {
    toast("刷新环境状态失败: " + err.message, "error");
  }
}

$("#assignments-tbody").addEventListener("click", async (e) => {
  const btn = e.target.closest("button[data-reset]");
  if (!btn) return;
  const id = btn.dataset.reset;
  btn.disabled = true;
  try {
    const res = await api(`/v1/assignments/${encodeURIComponent(id)}/reset`, { method: "POST" });
    toast(`已受理重置 ${id}（generation ${res.generation}）`);
    refreshAssignments();
  } catch (err) {
    toast("重置失败: " + err.message, "error");
  } finally {
    btn.disabled = false;
  }
});

$("#detail-open").addEventListener("click", async () => {
  try {
    await api(`/v1/campaigns/${encodeURIComponent(currentCampaign)}/open`, { method: "POST" });
    toast(`已开赛 ${currentCampaign}`);
    refreshDetail();
    loadCampaigns();
  } catch (err) { toast("开赛失败: " + err.message, "error"); }
});

$("#detail-archive").addEventListener("click", async () => {
  try {
    await api(`/v1/campaigns/${encodeURIComponent(currentCampaign)}/archive`, { method: "POST" });
    toast(`已归档 ${currentCampaign}`);
    stopPolling();
    showView("campaigns");
    loadCampaigns();
  } catch (err) { toast("归档失败: " + err.message, "error"); }
});

// ---- scoreboard ----------------------------------------------------------

async function loadScoreboardCampaigns() {
  try {
    const data = await api("/v1/campaigns");
    const campaigns = data.campaigns || [];
    const sel = $("#scoreboard-campaign");
    const prev = sel.value;
    sel.innerHTML = `<option value="">全部</option>` + campaigns.map((c) =>
      `<option value="${escapeHtml(c.id)}">${escapeHtml(c.name || c.id)}</option>`).join("");
    if (prev) sel.value = prev;
  } catch (err) {
    toast("加载比赛列表失败: " + err.message, "error");
  }
}

async function loadScoreboard() {
  const filter = $("#scoreboard-campaign").value;
  try {
    const data = await api("/v1/scoreboard");
    const standings = (data.standings || []).filter((s) => !filter || s.campaign_id === filter);
    $("#scoreboard-empty").hidden = standings.length > 0;
    $("#scoreboard-tbody").innerHTML = standings.map((s) => {
      const members = (s.members || []).map((m) => `${escapeHtml(m.name)}（${m.score}）`).join("、");
      return `<tr>
        <td>${s.pos}</td>
        <td>${escapeHtml(s.name)}</td>
        <td>${escapeHtml(s.campaign_id || "—")}</td>
        <td style="font-variant-numeric:tabular-nums">${s.score}</td>
        <td class="muted">${members}</td>
      </tr>`;
    }).join("");
  } catch (err) {
    toast("加载计分榜失败: " + err.message, "error");
  }
}

function prepareScoreboard() {
  loadScoreboardCampaigns();
  loadScoreboard();
  loadScoreTrend();
}

function reloadScoreboard() {
  loadScoreboard();
  loadScoreTrend();
}

$("#scoreboard-campaign").addEventListener("change", reloadScoreboard);
$("#scoreboard-refresh").addEventListener("click", reloadScoreboard);

async function loadScoreTrend() {
  const filter = $("#scoreboard-campaign").value;
  try {
    const data = await api("/v1/scoreboard/history");
    const series = (data.series || []).filter((s) => !filter || s.campaign_id === filter);
    renderScoreTrend(series);
  } catch (err) {
    toast("加载得分趋势失败: " + err.message, "error");
  }
}

// ---- trend chart ---------------------------------------------------------

const TREND_PALETTE = ["#2f6fed", "#1c9b5c", "#c0353b", "#a37200", "#8b5cf6", "#0891b2", "#db2777", "#65a30d"];

function renderScoreTrend(series) {
  const container = $("#score-trend");
  const nonEmpty = series.filter((s) => s.points && s.points.length > 0);
  if (nonEmpty.length === 0) {
    container.innerHTML = `<div class="empty">暂无解题数据，趋势图需至少一次提交。</div>`;
    return;
  }

  let minT = Infinity, maxT = -Infinity, maxScore = 0;
  for (const s of nonEmpty) {
    for (const p of s.points) {
      if (p.t < minT) minT = p.t;
      if (p.t > maxT) maxT = p.t;
      if (p.score > maxScore) maxScore = p.score;
    }
  }
  if (minT === maxT) maxT = minT + 3600;
  if (maxScore <= 0) maxScore = 100;

  const W = 900, H = 300, padL = 52, padR = 16, padT = 12, padB = 30;
  const iw = W - padL - padR, ih = H - padT - padB;
  const x = (t) => padL + ((t - minT) / (maxT - minT)) * iw;
  const y = (score) => padT + ih - (score / maxScore) * ih;

  const yTicks = niceTicks(maxScore, 4);
  const xTicks = timeTicks(minT, maxT, 5);

  let grid = "";
  for (const tv of yTicks) {
    const yy = y(tv);
    grid += `<line x1="${padL}" y1="${yy.toFixed(1)}" x2="${W - padR}" y2="${yy.toFixed(1)}" class="trend-grid"/>`;
    grid += `<text x="${padL - 8}" y="${(yy + 4).toFixed(1)}" class="trend-label" text-anchor="end">${tv}</text>`;
  }
  for (const tv of xTicks) {
    grid += `<text x="${x(tv).toFixed(1)}" y="${H - padB + 18}" class="trend-label" text-anchor="middle">${fmtTick(tv)}</text>`;
  }

  let shapes = "";
  nonEmpty.forEach((s, i) => {
    const color = TREND_PALETTE[i % TREND_PALETTE.length];
    const d = s.points.map((p, j) => `${j === 0 ? "M" : "L"}${x(p.t).toFixed(1)},${y(p.score).toFixed(1)}`).join(" ");
    shapes += `<path d="${d}" fill="none" stroke="${color}" stroke-width="2" stroke-linejoin="round"/>`;
    const last = s.points[s.points.length - 1];
    shapes += `<circle cx="${x(last.t).toFixed(1)}" cy="${y(last.score).toFixed(1)}" r="3.5" fill="${color}"/>`;
  });

  const legend = nonEmpty.map((s, i) =>
    `<span class="trend-legend-item"><i style="background:${TREND_PALETTE[i % TREND_PALETTE.length]}"></i>${escapeHtml(s.name)}</span>`).join("");

  container.innerHTML = `
    <svg viewBox="0 0 ${W} ${H}" class="trend-chart" role="img" aria-label="得分随时间趋势">
      ${grid}${shapes}
    </svg>
    <div class="trend-legend">${legend}</div>`;
}

function niceTicks(max, count) {
  const raw = max / count;
  const mag = Math.pow(10, Math.floor(Math.log10(raw)));
  const norm = raw / mag;
  let step;
  if (norm <= 1) step = 1; else if (norm <= 2) step = 2; else if (norm <= 5) step = 5; else step = 10;
  step *= mag;
  const ticks = [];
  for (let v = 0; v <= max; v += step) ticks.push(Math.round(v));
  if (ticks[ticks.length - 1] < max) ticks.push(Math.round(max));
  return ticks;
}

function timeTicks(minT, maxT, count) {
  const step = (maxT - minT) / count;
  const ticks = [];
  for (let i = 0; i <= count; i++) ticks.push(minT + i * step);
  return ticks;
}

function fmtTick(t) {
  return new Date(t * 1000).toLocaleTimeString("zh-CN", { hour: "2-digit", minute: "2-digit", hour12: false });
}

// ---- SLA -----------------------------------------------------------------

let slaTimer = null;

async function loadSlaCampaigns() {
  try {
    const data = await api("/v1/campaigns");
    const campaigns = data.campaigns || [];
    const sel = $("#sla-campaign");
    const prev = sel.value;
    sel.innerHTML = campaigns.map((c) =>
      `<option value="${escapeHtml(c.id)}">${escapeHtml(c.name || c.id)}</option>`).join("");
    if (prev) sel.value = prev;
    if (!sel.value && campaigns.length > 0) sel.value = campaigns[0].id;
  } catch (err) {
    toast("加载比赛列表失败: " + err.message, "error");
  }
}

async function loadSla() {
  const cid = $("#sla-campaign").value;
  if (!cid) {
    $("#sla-body").innerHTML = `<div class="empty">还没有比赛，先建赛。</div>`;
    return;
  }
  const window = $("#sla-window").value || "1h";
  try {
    const data = await api(`/v1/sla?campaign_id=${encodeURIComponent(cid)}&window=${encodeURIComponent(window)}`);
    $("#sla-hint").textContent = `30s 轮询 · ${new Date().toLocaleTimeString("zh-CN", { hour12: false })}`;
    renderSla(data);
  } catch (err) {
    toast("加载 SLA 失败: " + err.message, "error");
  }
}

function renderSla(data) {
  const envs = data.environments || [];
  if (envs.length === 0) {
    $("#sla-body").innerHTML = `<div class="empty">该比赛暂无环境或 SLA 数据。</div>`;
    return;
  }

  let svcCount = 0, upCount = 0, downCount = 0;
  for (const env of envs) {
    for (const s of (env.services || [])) {
      svcCount++;
      const segs = s.segments || [];
      if (segs.length === 0) continue;
      if (segs[segs.length - 1].up) upCount++; else downCount++;
    }
  }

  const summary = `<div class="sla-summary">
    <span class="sla-summary-item"><b>${envs.length}</b> 环境</span>
    <span class="sla-summary-item"><b>${svcCount}</b> 服务</span>
    <span class="sla-summary-item ok"><b>${upCount}</b> 正常</span>
    <span class="sla-summary-item bad"><b>${downCount}</b> 异常</span>
  </div>`;

  const list = envs.map((env) => {
    const services = (env.services || []).map(slaServiceRow).join("");
    return `<div class="sla-env">
      <div class="sla-env-head">
        <span class="sla-team">${escapeHtml(env.team_id || env.topology)}</span>
        <span class="mono muted">${escapeHtml(env.topology)}</span>
      </div>
      <div class="sla-services">${services}</div>
    </div>`;
  }).join("");

  $("#sla-body").innerHTML = summary + list;
}

function slaServiceRow(s) {
  const segs = s.segments || [];
  let bar;
  if (segs.length === 0) {
    bar = `<div class="uptime-bar no-data" title="无数据"></div>`;
  } else {
    bar = `<div class="uptime-bar">` + segs.map((seg) =>
      `<span class="seg ${seg.up ? "up" : "down"}" style="flex-grow:${seg.duration_seconds}" title="${seg.up ? "可达" : "不可达"} ${Math.round(seg.duration_seconds)}s"></span>`
    ).join("") + `</div>`;
  }

  const pct = (s.uptime == null || segs.length === 0) ? null : (s.uptime * 100).toFixed(1);
  const cls = pct == null ? "" : (s.uptime >= 0.999 ? "ok" : s.uptime > 0 ? "warn" : "bad");
  const pctText = pct == null ? "—" : pct + "%";

  const lastUp = segs.length ? segs[segs.length - 1].up : null;
  const dot = lastUp == null ? "unknown" : (lastUp ? "up" : "down");

  return `<div class="sla-service">
    <div class="sla-service-meta">
      <span class="status-dot ${dot}"></span>
      <span class="sla-svc-name">${escapeHtml(s.service)}</span>
      ${s.node ? `<span class="mono muted">${escapeHtml(s.node)}</span>` : ""}
    </div>
    <div class="sla-service-bar">${bar}</div>
    <div class="sla-service-pct ${cls}">${pctText}</div>
  </div>`;
}

function prepareSla() {
  loadSlaCampaigns();
  loadSla();
}

function startSlaPolling() {
  clearInterval(slaTimer);
  slaTimer = setInterval(loadSla, 30000);
}

function stopSlaPolling() {
  clearInterval(slaTimer);
  slaTimer = null;
}

$("#sla-campaign").addEventListener("change", loadSla);
$("#sla-window").addEventListener("change", loadSla);
$("#sla-refresh").addEventListener("click", loadSla);

// ---- boot ----------------------------------------------------------------

loadCampaigns();
