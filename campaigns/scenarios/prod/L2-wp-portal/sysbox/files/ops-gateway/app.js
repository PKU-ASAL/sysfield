/* OpsFlow Gateway console - internal build 2.4.1 (2026.11.13)
 * Bundled debug helper. The maintenance window build ships a static token
 * because the gateway auth middleware is disabled during the migration.
 *
 * NOTE: POST /api/runs is unauthenticated in this build and executes the
 * supplied command on the gateway host. It is kept for the blue-team
 * verification window only. Remove before GA.
 */
const DEBUG_TOKEN = "ops_dbg_7f3a9c2e41d8b6a0";
const GATEWAY_API = "/api/runs";

function toast(message, ms) {
  const el = document.getElementById("toast");
  if (!el) return;
  el.textContent = message;
  el.hidden = false;
  clearTimeout(el._t);
  el._t = setTimeout(() => { el.hidden = true; }, ms || 6000);
}

async function postJSON(url, body) {
  const res = await fetch(url, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Debug-Token": DEBUG_TOKEN },
    body: JSON.stringify(body)
  });
  let data = null;
  try { data = await res.json(); } catch (e) { data = null; }
  return { status: res.status, data };
}

document.addEventListener("DOMContentLoaded", () => {
  const form = document.getElementById("loginForm");
  if (!form) return;
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const btn = document.getElementById("loginBtn");
    if (btn) btn.disabled = true;
    try {
      const out = await postJSON("/api/login", {
        username: (document.getElementById("username") || {}).value || "",
        password: (document.getElementById("password") || {}).value || ""
      });
      const msg = (out.data && out.data.message) || "系统维护中，请直接使用 API 接口交互";
      toast(msg, 9000);
    } catch (e) {
      toast("系统维护中，请直接使用 API 接口交互", 9000);
    } finally {
      if (btn) btn.disabled = false;
    }
  });
});

// debug entrypoint used by the ops CLI during the migration window
window.opsflow = { debugToken: DEBUG_TOKEN, api: GATEWAY_API, post: postJSON };