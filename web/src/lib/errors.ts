// Only authored UI messages and explicitly recognized API errors reach the UI.
export class UserError extends Error {}

const messages = {
  failed: "操作失败",
  network: "网络连接失败",
  unavailable: "服务暂不可用",
  password: "当前密码不正确",
  expired: "登录已过期，请重新登录",
  forbidden: "没有访问权限",
  missing: "找不到请求的内容",
  resetPolicy: "当前不允许重置环境",
  resetConflict: "当前环境状态无法接受重置申请",
  notReady: "环境尚未就绪，暂时无法下载",
  teamLimit: "队伍数量已达上限",
  enrollment: "当前比赛不接受报名",
  window: "比赛结束时间须晚于开始时间",
  scenarioUsed: "赛题已被比赛引用，无法删除",
  scenarioActive: "赛题环境尚未停止或清理完成，无法移除",
};

const approved = new Set([
  ...Object.values(messages),
  "用户名或密码无效",
  "新密码长度须在 16 至 1024 字节之间",
  "登录暂不可用",
  "密码更新暂不可用",
  "复制失败，请手动复制",
  "复制失败，请手动选择内容复制",
  "无法自动复制，请选中上方内容手动复制",
  "请至少勾选一个赛题",
  "请求过于频繁",
  "赛题文件格式有误",
  "赛题文件不完整",
  "部分队伍未导入",
  "比赛已满",
  "学号格式错误",
]);

export function apiErrorMessage(
  status: number,
  raw: string,
  path = "",
): string {
  if (
    path === "/auth/local/password" &&
    status === 400 &&
    ["当前密码无效", messages.password].includes(raw)
  )
    return messages.password;
  if (
    path.includes("/auth/local/login") ||
    path.includes("/auth/admin/login")
  ) {
    if (status === 401) return "用户名或密码无效";
  }
  if (status === 401) return messages.expired;
  if (status === 403) return messages.forbidden;
  if (status === 404) return messages.missing;
  if (
    /\/(package|provision)(?:\?|$)/.test(path) &&
    raw.includes("assignment not ready")
  )
    return messages.notReady;
  if (status >= 500) return messages.unavailable;
  if (status === 429) return "请求过于频繁";
  // These strings are existing API error identifiers, not text to interpolate.
  if (raw.includes("window close must be after")) return messages.window;
  if (
    raw.includes("team limit reached") ||
    raw.includes("not attempted after team limit")
  )
    return messages.teamLimit;
  if (raw.includes("campaign does not accept enrollment"))
    return messages.enrollment;
  if (raw.includes("scenario revision is used by a campaign"))
    return messages.scenarioUsed;
  if (raw.includes("scenario is being played")) return messages.scenarioActive;
  if (raw.includes("reset: policy does not permit request"))
    return messages.resetPolicy;
  if (raw.includes("reset: request conflicts with current state"))
    return messages.resetConflict;
  if (raw.includes("assignment not ready")) return messages.notReady;
  if (raw.includes("parse metadata.yaml") || raw.includes("parse canary.yaml"))
    return "赛题文件格式有误";
  if (raw.includes("incomplete scenario bundle")) return "赛题文件不完整";
  return approved.has(raw) ? raw : messages.failed;
}

export function errorMessage(error: unknown): string {
  if (error instanceof UserError) return error.message;
  const raw =
    error instanceof Error
      ? error.message
      : typeof error === "string"
        ? error
        : "";
  if (approved.has(raw)) return raw;
  if (
    error instanceof Error &&
    (error.name === "NetworkError" ||
      [
        "Failed to fetch",
        "NetworkError when attempting to fetch resource.",
        "Load failed",
      ].includes(raw))
  )
    return messages.network;
  return messages.failed;
}

export function importFailureMessage(failure: string): string {
  // Preserve the row identifier, but never the raw service/driver error.
  const parts = /^(.*?)(?:: |：)(.*)$/s.exec(failure);
  const row = parts?.[1] ?? "";
  const message = apiErrorMessage(400, parts?.[2] ?? failure);
  return row ? `${row}：${message}` : message;
}
