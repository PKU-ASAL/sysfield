import { apiErrorMessage, UserError } from "./errors";

let sessionCSRFToken: string | undefined;
export function setSessionCSRFToken(token?: string) {
  sessionCSRFToken = token;
}

export class ApiError extends UserError {
  status: number;
  details: unknown;
  constructor(status: number, message: string, details?: unknown, path = "") {
    super(apiErrorMessage(status, message, path));
    this.status = status;
    this.details = details;
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (sessionCSRFToken && init.method && !["GET", "HEAD"].includes(init.method))
    headers.set("X-CSRF-Token", sessionCSRFToken);
  const res = await fetchResponse(path, {
    ...init,
    headers,
    credentials: "same-origin",
  });
  const data = await responseData(res);
  if (!res.ok) rejectResponse(res, data, path);
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  getRaw: async (path: string) => {
    const response = await fetchResponse(path, { credentials: "same-origin" });
    if (!response.ok)
      rejectResponse(response, await responseData(response), path);
    return response;
  },
  post: <T>(
    path: string,
    body?: unknown,
    extraHeaders?: Record<string, string>,
  ) =>
    request<T>(path, {
      method: "POST",
      headers: {
        ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
        ...extraHeaders,
      },
      body: body !== undefined ? JSON.stringify(body) : undefined,
    }),
  put: <T>(path: string, body: unknown) =>
    request<T>(path, {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
  patch: <T>(path: string, body: unknown) =>
    request<T>(path, {
      method: "PATCH",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    }),
};

// All browser requests use the same OAuth session and CSRF policy.
export const adminApi = {
  ...api,
  del: <T>(path: string, body?: unknown) =>
    request<T>(path, {
      method: "DELETE",
      headers:
        body !== undefined ? { "Content-Type": "application/json" } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    }),
};

async function fetchResponse(
  path: string,
  init: RequestInit,
): Promise<Response> {
  try {
    return await fetch(path, init);
  } catch {
    throw new UserError("网络连接失败");
  }
}

async function responseData(response: Response): Promise<unknown> {
  let text: string;
  try {
    text = await response.text();
  } catch {
    throw new UserError("网络连接失败");
  }
  if (!text) return null;
  try {
    return JSON.parse(text);
  } catch {
    if (response.ok) throw new UserError("加载失败");
    return null;
  }
}

function rejectResponse(
  response: Response,
  data: unknown,
  path: string,
): never {
  if (
    response.status === 401 &&
    path !== "/auth/session" &&
    path !== "/auth/team/join" &&
    !path.includes("/auth/admin/login") &&
    !path.includes("/auth/local/login")
  )
    window.dispatchEvent(new Event("cyberfield:session-expired"));
  const raw =
    data &&
    typeof data === "object" &&
    "error" in data &&
    typeof data.error === "string"
      ? data.error
      : "";
  throw new ApiError(response.status, raw, data, path);
}
