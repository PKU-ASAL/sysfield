type ErrorPayload = { code?: string; message?: string };

export class ApiError extends Error {
  constructor(public readonly status: number, public readonly code: string, message: string) { super(message); }
}

export function createApiClient(options: { baseURL: string; token: string; fetcher?: typeof fetch }) {
  const fetcher = options.fetcher ?? fetch;
  return {
    async get<T>(path: string): Promise<T> {
      const response = await fetcher(new URL(path, `${options.baseURL.replace(/\/$/, "")}/`), {
        headers: { Accept: "application/json", Authorization: `Bearer ${options.token}` },
      });
      const payload = await response.json().catch(() => ({})) as T & ErrorPayload;
      if (!response.ok) throw new ApiError(response.status, payload.code ?? "request_failed", payload.message ?? "请求失败");
      return payload;
    },
  };
}
