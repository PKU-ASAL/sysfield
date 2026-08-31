type ErrorPayload = { code?: string; message?: string };

export class ApiError extends Error {
  constructor(public readonly status: number, public readonly code: string, message: string) { super(message); }
}

export function createApiClient(options: { baseURL: string; token: string; fetcher?: typeof fetch }) {
  const fetcher = options.fetcher ?? fetch;
  const baseURL = options.baseURL.replace(/\/$/, "") + "/";

  const send = (path: string, init: RequestInit = {}) =>
    fetcher(new URL(path, baseURL), {
      ...init,
      headers: { Accept: "application/json", Authorization: `Bearer ${options.token}`, ...init.headers },
    });

  const decode = async <T>(response: Response): Promise<T> => {
    const payload = (await response.json().catch(() => ({}))) as T & ErrorPayload;
    if (!response.ok) throw new ApiError(response.status, payload.code ?? "request_failed", payload.message ?? "请求失败");
    return payload;
  };

  return {
    async get<T>(path: string, signal?: AbortSignal): Promise<T> {
      return decode<T>(await send(path, signal ? { signal } : {}));
    },
    async post<T>(path: string, body?: unknown, headers?: Record<string, string>): Promise<T> {
      return decode<T>(await send(path, {
        method: "POST",
        headers: { "Content-Type": "application/json", ...headers },
        body: body === undefined ? undefined : JSON.stringify(body),
      }));
    },
    async postText(path: string, headers?: Record<string, string>): Promise<string> {
      const response = await send(path, { method: "POST", headers });
      if (!response.ok) {
        const payload = (await response.json().catch(() => ({}))) as ErrorPayload;
        throw new ApiError(response.status, payload.code ?? "request_failed", payload.message ?? "请求失败");
      }
      return response.text();
    },
  };
}
