import { useRef } from "react";
import { adminApi, ApiError } from "../../lib/api";

// Reuse the same key after a lost response; a changed request gets a new key.
export function useScenarioChange(campaignId: string, version: number) {
  const previous = useRef<{ payload: string; key: string; version: number }>();
  return async (
    operation: "import" | "retire",
    body: Record<string, unknown>,
  ) => {
    const payload = JSON.stringify({
      operation,
      ...body,
      campaignId,
    });
    if (previous.current?.payload !== payload)
      previous.current = { payload, key: crypto.randomUUID(), version };
    try {
      return await adminApi.post(
        `/v1/campaigns/${encodeURIComponent(campaignId)}/scenarios/${operation}`,
        {
          ...body,
          expected_version: previous.current.version,
          idempotency_key: previous.current.key,
        },
      );
    } catch (error) {
      if (error instanceof ApiError && error.status === 409)
        previous.current = undefined;
      throw error;
    }
  };
}
