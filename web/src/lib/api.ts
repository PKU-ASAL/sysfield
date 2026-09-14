let sessionCSRFToken: string | undefined;
export function setSessionCSRFToken(token?: string) {
  sessionCSRFToken = token;
}

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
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
    throw new ApiError(res.status, msg);
  }
  return data as T;
}

export const api = {
  get: <T>(path: string) => request<T>(path),
  post: <T>(path: string, body?: unknown) =>
    request<T>(path, {
      method: "POST",
      headers:
        body !== undefined ? { "Content-Type": "application/json" } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    }),
};

// withToken returns an authenticated client for the /v1/contestant/* endpoints.
export function withToken(token: string) {
  const auth: Record<string, string> = token
    ? { Authorization: `Bearer ${token}` }
    : {};
  return {
    get: <T>(path: string) => request<T>(path, { headers: auth }),
    post: <T>(path: string, body?: unknown) =>
      request<T>(path, {
        method: "POST",
        headers: {
          ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
          ...auth,
        },
        body: body !== undefined ? JSON.stringify(body) : undefined,
      }),
  };
}

// adminApi is the authenticated client the management console uses: it attaches
// the stored admin token when present (open endpoints ignore it; admin-only
// endpoints require it).
export const adminApi = {
  get: <T>(path: string) => request<T>(path, { headers: adminAuth() }),
  post: <T>(path: string, body?: unknown) =>
    request<T>(path, {
      method: "POST",
      headers: {
        ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
        ...adminAuth(),
      },
      body: body !== undefined ? JSON.stringify(body) : undefined,
    }),
  del: <T>(path: string) =>
    request<T>(path, { method: "DELETE", headers: adminAuth() }),
};

function adminAuth(): Record<string, string> {
  const token = localStorage.getItem("cyberfield_admin_token");
  return token ? { Authorization: `Bearer ${token}` } : {};
}
