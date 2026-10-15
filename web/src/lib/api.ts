let sessionCSRFToken: string | undefined;
export function setSessionCSRFToken(token?: string) {
  sessionCSRFToken = token;
}

export class ApiError extends Error {
  status: number;
  details: unknown;
  constructor(status: number, message: string, details?: unknown) {
    super(message);
    this.status = status;
    this.details = details;
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  if (sessionCSRFToken && init.method && !["GET", "HEAD"].includes(init.method))
    headers.set("X-CSRF-Token", sessionCSRFToken);
  const res = await fetch(path, {
    ...init,
    headers,
    credentials: "same-origin",
  });
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!res.ok) {
    if (
      res.status === 401 &&
      path !== "/auth/session" &&
      !path.includes("/auth/admin/login")
    )
      window.dispatchEvent(new Event("cyberfield:session-expired"));
    const msg =
      data && typeof data === "object" && "error" in data
        ? String((data as { error: string }).error)
        : `${res.status} ${res.statusText}`;
    throw new ApiError(res.status, msg, data);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  getRaw: async (path: string) => {
    const response = await fetch(path, { credentials: "same-origin" });
    if (response.status === 401)
      window.dispatchEvent(new Event("cyberfield:session-expired"));
    if (!response.ok)
      throw new ApiError(response.status, `请求失败 (${response.status})`);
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
