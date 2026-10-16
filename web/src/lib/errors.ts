// Authored UI messages and public API errors can be displayed directly.
export class UserError extends Error {}

export function apiErrorMessage(
  status: number,
  message: string,
  path = "",
): string {
  if (message) return message;
  if (status === 401) {
    return path.includes("/auth/local/login") ||
      path.includes("/auth/admin/login")
      ? "用户名或密码无效"
      : "登录已过期，请重新登录";
  }
  if (status === 403) return "没有访问权限";
  if (status === 404) return "找不到请求的内容";
  if (status === 400) return "请求内容有误";
  if (status === 429) return "请求过于频繁";
  return status >= 500 ? "服务暂不可用" : "操作失败";
}

export function errorMessage(error: unknown): string {
  if (error instanceof UserError) return error.message;
  if (typeof error === "string") return error;
  if (
    error instanceof Error &&
    (error.name === "NetworkError" ||
      [
        "Failed to fetch",
        "NetworkError when attempting to fetch resource.",
        "Load failed",
      ].includes(error.message))
  )
    return "网络连接失败";
  return "操作失败";
}
