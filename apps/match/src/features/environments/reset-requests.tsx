import { errorMessage } from "../../lib/errors";
import { Textarea } from "@/components/ui/textarea";
import { useState, useRef, useId } from "react";
import { api as adminApi } from "../../lib/api";
import { useResource } from "../../hooks/use-resource";
import { ResourceState, Failure } from "../../components/page";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardContent,
  CardDescription,
} from "@/components/ui/card";
type ResetRequest = {
  id: string;
  status: string;
  reason: string;
  old_generation: number;
  new_generation?: number;
  failure?: string;
  abandoned_by?: string;
  abandon_reason?: string;
  abandoned_at?: string;
};
const labels: Record<string, string> = {
  awaiting_approval: "待审批",
  pending: "待执行",
  running: "撤销与清理中",
  rebuilding: "新环境准备中",
  succeeded: "已完成",
  failed: "失败",
  rejected: "已拒绝",
  abandoned: "已放弃等待（旧代隔离）",
};
export function ResetRequests({
  assignmentId,
  canApprove = true,
  readOnly = false,
}: {
  assignmentId: string;
  canApprove?: boolean;
  readOnly?: boolean;
}) {
  const reasonId = useId();
  const [reason, setReason] = useState("");
  const key = useRef<string>();
  const resource = useResource(
    `reset-requests:${assignmentId}`,
    () =>
      adminApi.get<{ requests: ResetRequest[] }>(
        `/v1/assignments/${encodeURIComponent(assignmentId)}/reset-requests`,
      ),
    3000,
  );
  const [pending, setPending] = useState<string>();
  const [error, setError] = useState<Error>();
  async function decide(id: string, decision: "approve" | "reject") {
    setPending(id);
    setError(undefined);
    try {
      await adminApi.post(
        `/v1/reset-requests/${encodeURIComponent(id)}/${decision}`,
      );
      resource.refresh();
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(undefined);
    }
  }
  async function abandon(id: string) {
    if (
      !window.confirm(
        "停止等待本次重置？旧代仍会隔离并继续清理，不会复用旧地址或 flag；其他题可以继续。",
      )
    )
      return;
    setPending(id);
    setError(undefined);
    try {
      await adminApi.post(
        `/v1/reset-requests/${encodeURIComponent(id)}/abandon`,
        { reason: "管理员放弃等待旧代清理" },
      );
      resource.refresh();
    } catch (e) {
      setError(e instanceof Error ? e : new Error(String(e)));
    } finally {
      setPending(undefined);
    }
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle>重置请求</CardTitle>
        {!readOnly && (
          <CardDescription>
            填写原因后提交；历史分数和日志会保留。
          </CardDescription>
        )}
      </CardHeader>
      <CardContent>
        {!readOnly && (
          <form
            className="flex flex-col gap-2"
            onSubmit={async (e) => {
              e.preventDefault();
              setPending("request");
              setError(undefined);
              try {
                await adminApi.post(
                  `/v1/assignments/${encodeURIComponent(assignmentId)}/reset`,
                  { reason },
                  { "Idempotency-Key": (key.current ??= crypto.randomUUID()) },
                );
                key.current = undefined;
                setReason("");
                resource.refresh();
              } catch (e) {
                setError(e instanceof Error ? e : new Error(String(e)));
              } finally {
                setPending(undefined);
              }
            }}
          >
            <label htmlFor={reasonId}>重置原因</label>
            <Textarea
              rows={3}
              id={reasonId}
              value={reason}
              maxLength={2000}
              required
              disabled={!!pending}
              onChange={(e) => {
                setReason(e.target.value);
                key.current = undefined;
              }}
            />
            <p className="text-xs text-muted-foreground">
              将清除环境改动、撤销现有接入并更换 flag；对抗模式需管理员审批。
            </p>
            <Button type="submit" disabled={!!pending || !reason.trim()}>
              提交重置申请
            </Button>
          </form>
        )}
        {error && <Failure error={error} />}
        <ResourceState resource={resource}>
          {!resource.error && resource.data?.requests.length === 0 && (
            <p className="py-3 text-sm text-muted-foreground">暂无重置请求</p>
          )}
          {resource.data?.requests.map((r) => (
            <div
              key={r.id}
              className="flex flex-wrap items-center gap-3 border-b py-3"
            >
              <span>{labels[r.status] ?? r.status}</span>
              {r.reason.length > 160 ? (
                <details className="min-w-0 basis-full">
                  <summary className="cursor-pointer break-words">
                    查看完整重置原因（{r.reason.length} 字符）
                  </summary>
                  <p className="mt-2 whitespace-pre-wrap break-all">
                    {r.reason}
                  </p>
                </details>
              ) : (
                <span className="whitespace-pre-wrap break-words">
                  {r.reason}
                </span>
              )}
              <span>
                G{r.old_generation}
                {r.new_generation === undefined
                  ? ""
                  : ` → G${r.new_generation}`}
              </span>
              {r.failure && <span>{errorMessage(r.failure)}</span>}
              {r.abandon_reason && (
                <span className="text-muted-foreground">
                  放弃原因：{r.abandon_reason}
                </span>
              )}
              {!readOnly && canApprove && r.status === "running" && (
                <Button
                  variant="outline"
                  disabled={!!pending}
                  onClick={() => abandon(r.id)}
                >
                  放弃等待（隔离旧代）
                </Button>
              )}
              {!readOnly && canApprove && r.status === "awaiting_approval" && (
                <>
                  <Button
                    disabled={!!pending}
                    onClick={() => decide(r.id, "approve")}
                  >
                    批准重置
                  </Button>
                  <Button
                    variant="outline"
                    disabled={!!pending}
                    onClick={() => decide(r.id, "reject")}
                  >
                    拒绝
                  </Button>
                </>
              )}
            </div>
          ))}
        </ResourceState>
      </CardContent>
    </Card>
  );
}
